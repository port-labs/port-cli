package workflows

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	createLabelCall = "api repos/acme/widgets/labels -f name=human-commits -f color=1D76DB -f description=Has commits authored by a human"
	addLabelCall    = "api -X POST repos/acme/widgets/issues/7/labels -f labels[]=human-commits"
	deleteLabelCall = "api -X DELETE repos/acme/widgets/issues/7/labels/human-commits"
)

const fakeGH = `#!/usr/bin/env bash
case "$*" in
  *" -X "* | *" -f "*)
    echo "$*" >>"$FAKE_GH_DIR/writes"
    [[ "$*" != "$FAKE_GH_FAILING_WRITE" ]]
    ;;
  "api --paginate repos/acme/widgets/pulls/7/commits?per_page=100") cat "$FAKE_GH_DIR/commits" ;;
  "api --paginate repos/acme/widgets/issues/7/labels") cat "$FAKE_GH_DIR/pr-labels" ;;
  "api repos/acme/widgets/labels/human-commits") cat "$FAKE_GH_DIR/repo-label" ;;
  *)
    echo "unexpected gh call: $*" >&2
    exit 1
    ;;
esac
`

type workflow struct {
	On          map[string]trigger `yaml:"on"`
	Permissions map[string]string  `yaml:"permissions"`
	Jobs        map[string]job     `yaml:"jobs"`
}

type trigger struct {
	Types []string `yaml:"types"`
}

type job struct {
	If          string            `yaml:"if"`
	Permissions map[string]string `yaml:"permissions"`
	Steps       []step            `yaml:"steps"`
}

type step struct {
	Uses string            `yaml:"uses"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
}

type commit struct {
	SHA     string       `json:"sha"`
	Author  *account     `json:"author"`
	Commit  commitDetail `json:"commit"`
	Parents []parent     `json:"parents"`
}

type account struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

type commitDetail struct {
	Author gitAuthor `json:"author"`
}

type gitAuthor struct {
	Name string `json:"name"`
}

type parent struct {
	SHA string `json:"sha"`
}

func TestLabelHumanCommits(t *testing.T) {
	human := commitBy("1111111aaaaaaaaa", &account{Login: "zelda-quux", Type: "User"}, "Zelda Quux")
	claude := commitBy("2222222bbbbbbbbb", &account{Login: "claude", Type: "User"}, "Claude")
	merge := human
	merge.Parents = []parent{{SHA: "p1"}, {SHA: "p2"}}

	tests := []struct {
		name             string
		commitPages      [][]commit
		commitsReadFails bool
		repoLabelMissing bool
		prLabels         []string
		failingWrite     string
		wantWrites       []string
		wantOutput       []string
		wantFailure      bool
	}{
		{
			name:             "human author and no label in the repository",
			commitPages:      [][]commit{{human}},
			repoLabelMissing: true,
			wantWrites:       []string{createLabelCall, addLabelCall},
		},
		{
			name:        "human author and label already in the repository",
			commitPages: [][]commit{{human}},
			wantWrites:  []string{addLabelCall},
		},
		{
			name:             "label creation fails",
			commitPages:      [][]commit{{human}},
			repoLabelMissing: true,
			failingWrite:     createLabelCall,
			wantWrites:       []string{createLabelCall, addLabelCall},
			wantOutput:       []string{"::warning::"},
		},
		{
			name:         "adding the label fails",
			commitPages:  [][]commit{{human}},
			failingWrite: addLabelCall,
			wantWrites:   []string{addLabelCall},
			wantFailure:  true,
		},
		{
			name:        "log shows the short SHA and no identity",
			commitPages: [][]commit{{human}},
			wantWrites:  []string{addLabelCall},
			wantOutput:  []string{"1111111\n"},
		},
		{
			name:        "human commit after an agent commit",
			commitPages: [][]commit{{claude, human}},
			wantWrites:  []string{addLabelCall},
		},
		{
			name:        "human commit on the second page",
			commitPages: [][]commit{{claude}, {human}},
			wantWrites:  []string{addLabelCall},
		},
		{
			name:        "author with no linked account",
			commitPages: [][]commit{{commitBy("3333333ccccccccc", nil, "Zelda Quux")}},
			wantWrites:  []string{addLabelCall},
		},
		{
			name:        "claude",
			commitPages: [][]commit{{claude}},
		},
		{
			name:        "cursoragent",
			commitPages: [][]commit{{commitBy("4444444ddddddddd", &account{Login: "cursoragent", Type: "User"}, "Cursor Agent")}},
		},
		{
			name:        "portmachineuser in mixed case",
			commitPages: [][]commit{{commitBy("4444444ddddddddd", &account{Login: "PortMachineUser", Type: "User"}, "Machine")}},
		},
		{
			name:        "port-port-labs-github-ocean",
			commitPages: [][]commit{{commitBy("4444444ddddddddd", &account{Login: "port-port-labs-github-ocean", Type: "User"}, "Ocean")}},
		},
		{
			name:        "account of type Bot",
			commitPages: [][]commit{{commitBy("4444444ddddddddd", &account{Login: "helper", Type: "Bot"}, "Helper")}},
		},
		{
			name:        "login ending in [bot]",
			commitPages: [][]commit{{commitBy("4444444ddddddddd", &account{Login: "dependabot[bot]", Type: "User"}, "Dependabot")}},
		},
		{
			name:        "unlinked author name ending in [bot]",
			commitPages: [][]commit{{commitBy("4444444ddddddddd", nil, "port-github-factory[bot]")}},
		},
		{
			name:        "only a merge commit by a human",
			commitPages: [][]commit{{merge}},
		},
		{
			name:        "no human commit left on a labelled PR",
			commitPages: [][]commit{{claude}},
			prLabels:    []string{"internal-factory", "human-commits"},
			wantWrites:  []string{deleteLabelCall},
		},
		{
			name:        "no human commit and a label with a similar name",
			commitPages: [][]commit{{claude}},
			prLabels:    []string{"human-commits-old"},
		},
		{
			name:             "reading the commits fails on a labelled PR",
			commitsReadFails: true,
			prLabels:         []string{"human-commits"},
			wantFailure:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if !tt.commitsReadFails {
				var pages strings.Builder
				for _, page := range tt.commitPages {
					pages.WriteString(toJSON(t, page))
				}
				writeFile(t, filepath.Join(dir, "commits"), pages.String(), 0o644)
			}
			if !tt.repoLabelMissing {
				writeFile(t, filepath.Join(dir, "repo-label"), "{}", 0o644)
			}
			labels := []map[string]string{}
			for _, name := range tt.prLabels {
				labels = append(labels, map[string]string{"name": name})
			}
			writeFile(t, filepath.Join(dir, "pr-labels"), toJSON(t, labels), 0o644)

			output, err := runLabelScript(t, dir, tt.failingWrite)

			if (err != nil) != tt.wantFailure {
				t.Errorf("script error = %v, want failure %v\n%s", err, tt.wantFailure, output)
			}
			if got := readWrites(t, dir); !slices.Equal(got, tt.wantWrites) {
				t.Errorf("write calls = %q, want %q\n%s", got, tt.wantWrites, output)
			}
			for _, want := range tt.wantOutput {
				if !strings.Contains(output, want) {
					t.Errorf("output should contain %q, got:\n%s", want, output)
				}
			}
			for _, identity := range []string{"zelda-quux", "Zelda Quux"} {
				if strings.Contains(output, identity) {
					t.Errorf("output should not contain %q, got:\n%s", identity, output)
				}
			}
		})
	}
}

func TestLabelHumanCommitsWorkflowIsSafeForForks(t *testing.T) {
	wf, labelJob := loadWorkflow(t)

	wantOn := map[string]trigger{
		"pull_request_target": {Types: []string{"opened", "synchronize", "reopened", "ready_for_review"}},
	}
	if !reflect.DeepEqual(wf.On, wantOn) {
		t.Errorf("triggers = %v, want %v", wf.On, wantOn)
	}
	if labelJob.If != "" {
		t.Errorf("job should run for drafts and forks, got if: %s", labelJob.If)
	}
	if want := map[string]string{"pull-requests": "write"}; !maps.Equal(wf.Permissions, want) {
		t.Errorf("permissions = %v, want %v", wf.Permissions, want)
	}
	if labelJob.Permissions != nil {
		t.Errorf("job should not override the permissions, got %v", labelJob.Permissions)
	}
	if uses := labelJob.Steps[0].Uses; uses != "" {
		t.Errorf("step should not use an action, got %s", uses)
	}
	if strings.Contains(labelJob.Steps[0].Run, "${{") {
		t.Error("script should take values from env, not from expressions")
	}
}

func commitBy(sha string, author *account, name string) commit {
	return commit{
		SHA:     sha,
		Author:  author,
		Commit:  commitDetail{Author: gitAuthor{Name: name}},
		Parents: []parent{{SHA: "p1"}},
	}
}

func loadWorkflow(t *testing.T) (workflow, job) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "label-human-commits.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf workflow
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("parse workflow: %v", err)
	}
	labelJob, ok := wf.Jobs["human-commits"]
	if !ok || len(wf.Jobs) != 1 || len(labelJob.Steps) != 1 {
		t.Fatalf("workflow should have one job, human-commits, with one step, got %+v", wf.Jobs)
	}
	return wf, labelJob
}

func runLabelScript(t *testing.T, dir, failingWrite string) (string, error) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is required in CI: %v", tool, err)
			}
			t.Skipf("%s is not installed", tool)
		}
	}
	writeFile(t, filepath.Join(dir, "gh"), fakeGH, 0o755)

	_, labelJob := loadWorkflow(t)
	labelStep := labelJob.Steps[0]
	cmd := exec.Command("bash", "-c", labelStep.Run)
	cmd.Env = append(os.Environ(),
		"PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_GH_DIR="+dir,
		"FAKE_GH_FAILING_WRITE="+failingWrite,
	)
	expressions := strings.NewReplacer(
		"${{ github.token }}", "fake-token",
		"${{ github.repository }}", "acme/widgets",
		"${{ github.event.pull_request.number }}", "7",
	)
	for name, value := range labelStep.Env {
		cmd.Env = append(cmd.Env, name+"="+expressions.Replace(value))
	}
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func readWrites(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "writes"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}
