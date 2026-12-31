package import_module

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/port-labs/port-cli/internal/api"
	entitystream "github.com/port-labs/port-cli/internal/modules/entity_stream"
)

func TestPartitionEntities_FiltersByBlueprintOptions(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "export.json")
	content := `{
  "entities": [
    {"identifier":"svc-1","blueprint":"service"},
    {"identifier":"hidden-1","blueprint":"hidden"},
    {"identifier":"user-1","blueprint":"_user"}
  ]
}`
	if err := os.WriteFile(inputPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write export: %v", err)
	}

	partitions, err := partitionEntities(inputPath, Options{
		SkipSystemBlueprints: true,
		ExcludeBlueprints:    []string{"hidden"},
	})
	if err != nil {
		t.Fatalf("partitionEntities error: %v", err)
	}
	defer partitions.cleanup()

	list := partitions.list()
	if len(list) != 1 {
		t.Fatalf("expected 1 partition, got %d: %v", len(list), list)
	}
	if list[0].Blueprint != "service" {
		t.Fatalf("expected service partition, got %q", list[0].Blueprint)
	}

	var entities []api.Entity
	if err := forEachPartitionEntity(context.Background(), list[0].Path, func(entity api.Entity) error {
		entities = append(entities, entity)
		return nil
	}); err != nil {
		t.Fatalf("read partition entities: %v", err)
	}
	if len(entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(entities))
	}
	if entities[0]["identifier"] != "svc-1" {
		t.Fatalf("unexpected entity: %v", entities[0])
	}
}

func TestOrderByRequiredRelations(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		required map[string]map[string]string
		want     []string
	}{
		{"keeps given order without required relations", []string{"service", "gone", "later"}, nil, []string{"service", "gone", "later"}},
		{"moves required target first", []string{"service", "zone"}, map[string]map[string]string{"service": {"zone": "zone"}}, []string{"zone", "service"}},
		{"orders transitive chains", []string{"a", "b", "c"}, map[string]map[string]string{"a": {"b": "b"}, "b": {"c": "c"}}, []string{"c", "b", "a"}},
		{"ignores targets not being imported", []string{"service"}, map[string]map[string]string{"service": {"zone": "zone"}}, []string{"service"}},
		{"ignores required relations to itself", []string{"node", "a"}, map[string]map[string]string{"node": {"parent": "node"}}, []string{"node", "a"}},
		{"terminates on cycles", []string{"a", "b"}, map[string]map[string]string{"a": {"b": "b"}, "b": {"a": "a"}}, []string{"b", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := orderByRequiredRelations(tt.input, tt.required)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

func TestSelfRequiredIndexLevels(t *testing.T) {
	if newSelfRequiredIndex("node", map[string]string{"zone": "zone"}) != nil {
		t.Fatal("expected no index without a required relation to the blueprint itself")
	}

	index := newSelfRequiredIndex("node", map[string]string{"parent": "node", "zone": "zone"})
	for _, entity := range []api.Entity{
		{"identifier": "leaf", "relations": map[string]interface{}{"parent": "mid", "zone": "z"}},
		{"identifier": "mid", "relations": map[string]interface{}{"parent": []interface{}{"root", "existing"}}},
		{"identifier": "root", "relations": map[string]interface{}{"parent": "root"}},
		{"identifier": "orphan", "relations": map[string]interface{}{"parent": "existing"}},
		{"identifier": "cycle-a", "relations": map[string]interface{}{"parent": "cycle-b"}},
		{"identifier": "cycle-b", "relations": map[string]interface{}{"parent": "cycle-a"}},
	} {
		index.add(entity)
	}
	levels := index.levels()
	levelOf := map[string]int{}
	for idx, level := range levels {
		for id := range level {
			levelOf[id] = idx
		}
	}
	if len(levelOf) != 6 {
		t.Fatalf("expected every entity in a level, got %v", levels)
	}
	if levelOf["root"] != 0 || levelOf["orphan"] != 0 {
		t.Errorf("entities whose required entities exist or are themselves must come first, got %v", levelOf)
	}
	if levelOf["root"] >= levelOf["mid"] || levelOf["mid"] >= levelOf["leaf"] {
		t.Errorf("expected root before mid before leaf, got %v", levelOf)
	}
	if levelOf["cycle-a"] == levelOf["cycle-b"] {
		t.Errorf("expected the cycle to be cut into two levels, got %v", levelOf)
	}
}

func TestSelfRequiredIndexLevels_DeepChainAndDeterministicCycle(t *testing.T) {
	build := func(entities ...api.Entity) map[string]int {
		index := newSelfRequiredIndex("node", map[string]string{"parent": "node"})
		for _, entity := range entities {
			index.add(entity)
		}
		levelOf := map[string]int{}
		for idx, level := range index.levels() {
			for id := range level {
				levelOf[id] = idx
			}
		}
		return levelOf
	}
	node := func(id, parent string) api.Entity {
		return api.Entity{"identifier": id, "relations": map[string]interface{}{"parent": parent}}
	}

	chain := build(node("e", "d"), node("d", "c"), node("c", "b"), node("b", "a"), node("a", "a"))
	for id, want := range map[string]int{"a": 0, "b": 1, "c": 2, "d": 3, "e": 4} {
		if chain[id] != want {
			t.Errorf("chain level of %s = %d; want %d (%v)", id, chain[id], want, chain)
		}
	}

	for n := 0; n < 20; n++ {
		cycle := build(node("a", "b"), node("b", "c"), node("c", "a"))
		if cycle["b"] != 1 || cycle["c"] != 0 || cycle["a"] != 2 {
			t.Fatalf("expected the cycle to be cut at the same place every run, got %v", cycle)
		}
	}
}

func TestProcessEntityFile_QueuesOnlyEntitiesWithOptionalRelations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "changed.jsonl")
	lines := `{"identifier":"plain","blueprint":"svc"}
{"identifier":"required-only","blueprint":"svc","relations":{"owner":"team-1"}}
{"identifier":"linked","blueprint":"svc","relations":{"owner":"team-1","dep":"other"}}
`
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	var calls []bulkCall
	importer := NewImporter(bulkRecordingServer(t, nil, &calls))
	phase := &entityPhase{progress: &phaseProgress{name: "Test", total: 3}, result: &Result{}, required: map[string]map[string]string{"svc": {"owner": "team"}}, queue: newRelationQueue()}

	if err := importer.processEntityFile(context.Background(), "svc", path, nil, phase); err != nil {
		t.Fatalf("processEntityFile: %v", err)
	}
	if !reflect.DeepEqual(phase.queue.created, map[string]bool{"linked": true}) || len(phase.queue.existing) != 0 {
		t.Errorf("expected only linked to be queued for Phase 2, got %+v", phase.queue)
	}
	if len(calls) != 1 || len(calls[0].entities) != 3 {
		t.Errorf("expected all three entities to be created, got %+v", calls)
	}
}

type bulkCall struct {
	blueprint string
	upsert    string
	entities  []map[string]interface{}
}

func bulkRecordingServer(t *testing.T, blueprints []map[string]interface{}, calls *[]bulkCall) *api.Client {
	var mu sync.Mutex
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if authHandler(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/blueprints":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": blueprints})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities-count"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "count": 0})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "entities": []interface{}{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/entities/bulk"):
			var body struct {
				Entities []map[string]interface{} `json:"entities"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			bp := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/blueprints/"), "/entities/bulk")
			mu.Lock()
			*calls = append(*calls, bulkCall{bp, r.URL.Query().Get("upsert"), body.Entities})
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []interface{}{}})
		default:
			http.NotFound(w, r)
		}
	})
	return client
}

func TestImportEntitiesFromStream_RelationOrdering(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "export.json")
	content := `{
  "entities": [
    {"identifier":"run-1","blueprint":"workflowRun","team":[],"relations":{"service":"svc-1"}},
    {"identifier":"dep-1","blueprint":"deployment","relations":{"run":"run-1"}},
    {"identifier":"svc-1","blueprint":"service","relations":{"zone":"zone-1","domain":"dom-1"}},
    {"identifier":"svc-2","blueprint":"service","relations":{"zone":"zone-1"}},
    {"identifier":"zone-1","blueprint":"zone"},
    {"identifier":"dom-1","blueprint":"domain"}
  ]
}`
	if err := os.WriteFile(inputPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write export: %v", err)
	}

	var calls []bulkCall
	client := bulkRecordingServer(t, []map[string]interface{}{
		{"identifier": "zone"},
		{"identifier": "domain"},
		{"identifier": "service", "relations": map[string]interface{}{
			"zone":   map[string]interface{}{"target": "zone", "required": true},
			"domain": map[string]interface{}{"target": "domain", "required": false},
		}},
		{
			"identifier": "workflowRun", "ownership": map[string]interface{}{"type": "Inherited", "path": "service"},
			"relations": map[string]interface{}{"service": map[string]interface{}{"target": "service"}},
		},
		{"identifier": "deployment", "relations": map[string]interface{}{"run": map[string]interface{}{"target": "workflowRun"}}},
	}, &calls)

	importer := NewImporter(client)
	if err := importer.ImportEntitiesFromStream(context.Background(), inputPath, Options{}, &Result{}, false); err != nil {
		t.Fatalf("ImportEntitiesFromStream error: %v", err)
	}

	firstRelationCall := -1
	created := map[string]int{}
	relationBodies := map[string]interface{}{}
	for idx, call := range calls {
		for _, e := range call.entities {
			if _, ok := e["team"]; ok && call.blueprint == "workflowRun" {
				t.Errorf("team must not be sent for inherited-ownership blueprint: %v", e)
			}
		}
		if call.upsert == "true" {
			if firstRelationCall == -1 {
				firstRelationCall = idx
			}
			for _, e := range call.entities {
				relationBodies[fmt.Sprint(e["identifier"])] = e["relations"]
			}
			continue
		}
		if firstRelationCall != -1 {
			t.Fatalf("entity create for %s sent after relation updates started: %+v", call.blueprint, calls)
		}
		created[call.blueprint] = idx
		for _, e := range call.entities {
			if call.blueprint == "service" {
				if !reflect.DeepEqual(e["relations"], map[string]interface{}{"zone": "zone-1"}) {
					t.Errorf("expected only the required relation on create, got %v", e["relations"])
				}
			} else if e["relations"] != nil {
				t.Errorf("expected no relations on create for %s, got %v", call.blueprint, e["relations"])
			}
		}
	}
	if len(created) != 5 || firstRelationCall == -1 {
		t.Fatalf("expected 5 blueprint creates followed by relation updates, got %+v", calls)
	}
	if created["zone"] > created["service"] {
		t.Errorf("zone (required relation target) must be created before service, got order %v", created)
	}
	wantRelations := map[string]interface{}{
		"svc-1": map[string]interface{}{"zone": "zone-1", "domain": "dom-1"},
		"run-1": map[string]interface{}{"service": "svc-1"},
		"dep-1": map[string]interface{}{"run": "run-1"},
	}
	if !reflect.DeepEqual(relationBodies, wantRelations) {
		t.Errorf("expected relation updates %v, got %v", wantRelations, relationBodies)
	}
}

// entityStore behaves like Port: creating an existing entity answers 409 and leaves it unchanged, an upsert replaces it unless it merges.
type entityStore struct {
	mu       sync.Mutex
	entities map[string]map[string]interface{}
	writes   map[string]int
	onWrite  func(blueprint string)
	reject   map[string]bool
	missing  string // relations to this entity are rejected
}

func (s *entityStore) client(t *testing.T, blueprints []map[string]interface{}) *api.Client {
	s.writes = make(map[string]int)
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if authHandler(w, r) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		bp := strings.Split(strings.TrimPrefix(r.URL.Path, "/blueprints/"), "/")[0]
		switch {
		case r.URL.Path == "/blueprints":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": blueprints})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/entities/bulk"):
			if s.onWrite != nil {
				s.onWrite(bp)
			}
			var body struct {
				Entities []map[string]interface{} `json:"entities"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			failures := []map[string]interface{}{}
			for _, e := range body.Entities {
				id := fmt.Sprint(e["identifier"])
				_, exists := s.entities[id]
				if exists && r.URL.Query().Get("upsert") != "true" {
					failures = append(failures, map[string]interface{}{"identifier": id, "statusCode": 409, "message": "taken"})
					continue
				}
				if s.reject[id] {
					failures = append(failures, map[string]interface{}{"identifier": id, "statusCode": 422, "message": "rejected"})
					continue
				}
				relations, _ := e["relations"].(map[string]interface{})
				if slices.Contains(slices.Collect(maps.Values(relations)), interface{}(s.missing)) && s.missing != "" {
					failures = append(failures, map[string]interface{}{"identifier": id, "statusCode": 404, "message": s.missing + " does not exist"})
					continue
				}
				if exists && r.URL.Query().Get("merge") == "true" {
					merged := maps.Clone(s.entities[id])
					oldRelations, _ := merged["relations"].(map[string]interface{})
					mergedRelations := maps.Clone(oldRelations)
					maps.Copy(mergedRelations, relations)
					maps.Copy(merged, e)
					merged["relations"] = mergedRelations
					e = merged
				}
				s.entities[id] = e
				s.writes[id]++
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": failures})
		case strings.HasSuffix(r.URL.Path, "/entities-count"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "count": 0})
		case strings.HasSuffix(r.URL.Path, "/entities"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "entities": []interface{}{}})
		default:
			http.NotFound(w, r)
		}
	})
	return client
}

func TestImportEntities_ExistingEntityKeepsRelationsUntilUpdated(t *testing.T) {
	const content = `{"entities": [
    {"identifier":"a-old","blueprint":"a","title":"New","relations":{"b":"b-new"}},
    {"identifier":"a-rejected","blueprint":"a","title":"New","relations":{"b":"b-new"}},
    {"identifier":"a-missing","blueprint":"a","title":"New","relations":{"b":"b-gone"}},
    {"identifier":"a-new","blueprint":"a","relations":{"b":"b-new"}},
    {"identifier":"a-plain","blueprint":"a","title":"New"},
    {"identifier":"b-new","blueprint":"b"}
  ]}`
	paths := map[string]func(*Importer, *Result) error{
		"streaming": func(i *Importer, result *Result) error {
			inputPath := filepath.Join(t.TempDir(), "export.json")
			if err := os.WriteFile(inputPath, []byte(content), 0o600); err != nil {
				return err
			}
			return i.ImportEntitiesFromStream(context.Background(), inputPath, Options{}, result, false)
		},
		"non-streaming": func(i *Importer, result *Result) error {
			var data struct {
				Entities []api.Entity `json:"entities"`
			}
			if err := json.Unmarshal([]byte(content), &data); err != nil {
				return err
			}
			return i.ImportEntities(context.Background(), data.Entities, true, result)
		},
	}
	for name, run := range paths {
		t.Run(name, func(t *testing.T) {
			oldRelations := func() map[string]interface{} { return map[string]interface{}{"b": "b-old"} }
			store := &entityStore{
				entities: map[string]map[string]interface{}{
					"a-old":      {"identifier": "a-old", "relations": oldRelations()},
					"a-rejected": {"identifier": "a-rejected", "relations": oldRelations()},
					"a-missing":  {"identifier": "a-missing", "relations": oldRelations()},
					"a-plain":    {"identifier": "a-plain"},
				},
				reject:  map[string]bool{"a-rejected": true},
				missing: "b-gone",
			}
			store.onWrite = func(string) {
				if store.entities["a-old"]["relations"] == nil {
					t.Error("the existing entity lost its relations during the import")
				}
			}
			importer := NewImporter(store.client(t, []map[string]interface{}{{"identifier": "a"}, {"identifier": "b"}}))
			result := &Result{}
			if err := run(importer, result); err != nil {
				t.Fatalf("import: %v", err)
			}

			if got := store.entities["a-old"]; got["title"] != "New" || !reflect.DeepEqual(got["relations"], map[string]interface{}{"b": "b-new"}) {
				t.Errorf("expected the existing entity to end up complete, got %v", got)
			}
			if store.writes["a-old"] != 1 {
				t.Errorf("expected the existing entity to be written once, got %d", store.writes["a-old"])
			}
			if !reflect.DeepEqual(store.entities["a-rejected"]["relations"], oldRelations()) {
				t.Errorf("expected the rejected entity to stay as it was, got %v", store.entities["a-rejected"])
			}
			if got := store.entities["a-missing"]; got["title"] != "New" || !reflect.DeepEqual(got["relations"], oldRelations()) {
				t.Errorf("expected a missing related entity to cost only the relations, got %v", got)
			}
			if result.EntitiesCreated != 2 || result.EntitiesUpdated != 3 {
				t.Errorf("created=%d updated=%d; want 2 and 3 (a-rejected must not count)", result.EntitiesCreated, result.EntitiesUpdated)
			}
			errs := strings.Join(importer.CollectedErrors(), "\n")
			if len(importer.CollectedErrors()) != 2 || !strings.Contains(errs, "a-rejected") || !strings.Contains(errs, "updated without its relations: b-gone does not exist") {
				t.Errorf("expected one error each for a-rejected and a-missing, got %v", errs)
			}
		})
	}
}

func TestImportEntitiesOfBlueprints_KeepsOnlyRelationEntitiesOnDisk(t *testing.T) {
	tempDir := t.TempDir()
	var onDisk string
	store := &entityStore{entities: map[string]map[string]interface{}{}}
	store.onWrite = func(blueprint string) {
		if blueprint != "b" {
			return
		}
		files, _ := filepath.Glob(filepath.Join(tempDir, "*"))
		for _, file := range files {
			if strings.HasPrefix(filepath.Base(file), "b-changed-") {
				continue
			}
			content, _ := os.ReadFile(file)
			onDisk += string(content)
		}
	}
	client := store.client(t, []map[string]interface{}{{"identifier": "a"}, {"identifier": "b"}})
	entities := func(items ...api.Entity) entitystream.PageIterator {
		return entitystream.EntityIterator(len(items), func(yield func(api.Entity) error) error {
			for _, item := range items {
				if err := yield(item); err != nil {
					return err
				}
			}
			return nil
		})
	}
	blueprints := []BlueprintEntities{
		{Blueprint: "a", Entities: entities(
			api.Entity{"identifier": "a-plain", "blueprint": "a"},
			api.Entity{"identifier": "a-linked", "blueprint": "a", "relations": map[string]interface{}{"b": "b-1"}},
		)},
		{Blueprint: "b", Entities: entities(api.Entity{"identifier": "b-1", "blueprint": "b"})},
	}
	if err := NewImporter(client).ImportEntitiesOfBlueprints(context.Background(), blueprints, entitystream.FromAPI(client), EntityStreamOptions{}, &Result{}, false, nil, tempDir); err != nil {
		t.Fatalf("ImportEntitiesOfBlueprints: %v", err)
	}
	if !strings.Contains(onDisk, "a-linked") || strings.Contains(onDisk, "a-plain") {
		t.Errorf("expected only the entity with relations to be kept on disk, got %q", onDisk)
	}
	if leftovers, _ := os.ReadDir(tempDir); len(leftovers) != 0 {
		t.Errorf("expected temporary files to be removed, found %d", len(leftovers))
	}
}

func TestImportEntitiesFromStream_SelfRequiredParentsFirst(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "export.json")
	content := `{
  "entities": [
    {"identifier":"leaf","blueprint":"node","relations":{"parent":"mid"}},
    {"identifier":"mid","blueprint":"node","relations":{"parent":"root"}},
    {"identifier":"root","blueprint":"node","relations":{"parent":"root"}}
  ]
}`
	if err := os.WriteFile(inputPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write export: %v", err)
	}

	var calls []bulkCall
	client := bulkRecordingServer(t, []map[string]interface{}{
		{"identifier": "node", "relations": map[string]interface{}{
			"parent": map[string]interface{}{"target": "node", "required": true},
		}},
	}, &calls)

	importer := NewImporter(client)
	if err := importer.ImportEntitiesFromStream(context.Background(), inputPath, Options{}, &Result{}, false); err != nil {
		t.Fatalf("ImportEntitiesFromStream error: %v", err)
	}

	var order []string
	for _, call := range calls {
		if call.upsert == "true" {
			t.Errorf("entities with only required relations need no relation update, got %+v", call)
		}
		for _, e := range call.entities {
			order = append(order, fmt.Sprint(e["identifier"]))
			if e["relations"] == nil {
				t.Errorf("expected the required relation on create, got %v", e)
			}
		}
	}
	if !reflect.DeepEqual(order, []string{"root", "mid", "leaf"}) || len(calls) != 3 {
		t.Errorf("expected root, mid and leaf in separate creates, got %+v", calls)
	}
}

func TestImportEntitiesOfBlueprints_PhaseOneErrorStillSetsQueuedRelations(t *testing.T) {
	var calls []bulkCall
	client := bulkRecordingServer(t, []map[string]interface{}{{"identifier": "a"}, {"identifier": "b"}}, &calls)
	importer := NewImporter(client)

	tempDir := t.TempDir()
	blueprints := []BlueprintEntities{
		{Blueprint: "a", Entities: entitystream.EntityIterator(1, func(yield func(api.Entity) error) error {
			return yield(api.Entity{"identifier": "a-1", "blueprint": "a", "relations": map[string]interface{}{"b": "b-1"}})
		})},
		{Blueprint: "b", Entities: entitystream.EntityIterator(1, func(yield func(api.Entity) error) error {
			return errors.New("read failed")
		})},
	}
	err := importer.ImportEntitiesOfBlueprints(context.Background(), blueprints, entitystream.FromAPI(client), EntityStreamOptions{}, &Result{}, false, nil, tempDir)
	if err == nil || !strings.Contains(err.Error(), "entities b") || !strings.Contains(err.Error(), "read failed") {
		t.Fatalf("expected the b read error, got %v", err)
	}

	relationUpdated := false
	for _, call := range calls {
		if call.blueprint == "a" && call.upsert == "true" {
			relationUpdated = true
		}
	}
	if !relationUpdated {
		t.Errorf("expected the relations of a, which was already created, to still be set, got %+v", calls)
	}
	if leftovers, _ := os.ReadDir(tempDir); len(leftovers) != 0 {
		t.Errorf("expected temporary files to be removed, found %d", len(leftovers))
	}
}

func TestImportEntitiesOfBlueprints_CancelledPhase1ReportsAndCleansUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The first level is created, then the context is cancelled so the second level's
	// read fails mid-blueprint.
	var mu sync.Mutex
	bulkCalls := 0
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if authHandler(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/blueprints":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": []map[string]interface{}{
				{"identifier": "node", "relations": map[string]interface{}{
					"parent": map[string]interface{}{"target": "node", "required": true},
				}},
			}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "entities": []interface{}{}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities-count"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "count": 0})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/entities/bulk"):
			mu.Lock()
			bulkCalls++
			mu.Unlock()
			cancel()
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []interface{}{}})
		default:
			http.NotFound(w, r)
		}
	})

	tempDir := t.TempDir()
	blueprints := []BlueprintEntities{{Blueprint: "node", Entities: entitystream.EntityIterator(2, func(yield func(api.Entity) error) error {
		if err := yield(api.Entity{"identifier": "child", "blueprint": "node", "relations": map[string]interface{}{"parent": "root"}}); err != nil {
			return err
		}
		return yield(api.Entity{"identifier": "root", "blueprint": "node", "relations": map[string]interface{}{"parent": "root", "friend": "root"}})
	})}}

	importer := NewImporter(client)
	err := importer.ImportEntitiesOfBlueprints(ctx, blueprints, entitystream.FromAPI(client), EntityStreamOptions{}, &Result{}, false, nil, tempDir)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "entities node") {
		t.Fatalf("expected the cancelled Phase 1 to be reported, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if bulkCalls != 1 {
		t.Errorf("expected only the first level to be created, got %d bulk calls", bulkCalls)
	}
	if leftovers, _ := os.ReadDir(tempDir); len(leftovers) != 0 {
		t.Errorf("expected temporary files to be removed, found %d", len(leftovers))
	}
}

func TestForEachPartitionEntityRespectsContextCancellation(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "entities.jsonl")
	if err := os.WriteFile(inputPath, []byte(`{"identifier":"svc-1","blueprint":"service"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write jsonl: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := forEachPartitionEntity(ctx, inputPath, func(entity api.Entity) error {
		t.Fatalf("yield should not be called after cancellation: %v", entity)
		return nil
	})
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestImportBlueprintEntities_DryRunUsesInjectedSourcesAndFilters(t *testing.T) {
	importer := NewImporter(api.NewClient(api.ClientOpts{}))
	currentSource := entitystream.BlueprintEntitySourceFunc(func(ctx context.Context, blueprintID string, yield func([]api.Entity) error) error {
		if blueprintID != "service" {
			t.Fatalf("expected service current lookup, got %q", blueprintID)
		}
		return yield([]api.Entity{{
			"identifier": "svc-existing",
			"blueprint":  "service",
			"properties": map[string]interface{}{"tier": "gold"},
		}})
	})
	desired := entitystream.EntityIterator(1, func(yield func(api.Entity) error) error {
		for _, entity := range []api.Entity{
			{"identifier": "svc-new", "blueprint": "service"},
			{"identifier": "svc-existing", "blueprint": "service", "properties": map[string]interface{}{"tier": "gold"}},
			{"identifier": "svc-filtered", "blueprint": "service"},
			{"identifier": "pkg-1", "blueprint": "package"},
		} {
			if err := yield(entity); err != nil {
				return err
			}
		}
		return nil
	})

	result := &Result{}
	skipped := 0
	err := importer.ImportBlueprintEntities(
		context.Background(),
		"service",
		desired,
		currentSource,
		EntityStreamOptions{
			EntityIDs: []string{"svc-new", "svc-existing"},
			OnEntitySkipped: func(api.Entity) {
				skipped++
			},
		},
		result,
		true,
		&EntityImportContext{},
		t.TempDir(),
	)
	if err != nil {
		t.Fatalf("ImportBlueprintEntities error: %v", err)
	}

	if result.EntitiesCreated != 1 {
		t.Fatalf("expected one created entity, got %d", result.EntitiesCreated)
	}
	if result.EntitiesUpdated != 0 {
		t.Fatalf("expected no updated entities, got %d", result.EntitiesUpdated)
	}
	if skipped != 1 {
		t.Fatalf("expected one skipped entity, got %d", skipped)
	}
}

func TestImportBlueprintEntities_CurrentSource410TreatsTargetAsEmpty(t *testing.T) {
	importer := NewImporter(api.NewClient(api.ClientOpts{}))
	currentSource := entitystream.BlueprintEntitySourceFunc(func(ctx context.Context, blueprintID string, yield func([]api.Entity) error) error {
		return errors.New("API request failed: 410 Gone")
	})
	desired := entitystream.EntityIterator(1, func(yield func(api.Entity) error) error {
		return yield(api.Entity{"identifier": "svc-1", "blueprint": "service"})
	})

	result := &Result{}
	err := importer.ImportBlueprintEntities(
		context.Background(),
		"service",
		desired,
		currentSource,
		EntityStreamOptions{},
		result,
		true,
		&EntityImportContext{},
		t.TempDir(),
	)
	if err != nil {
		t.Fatalf("ImportBlueprintEntities error: %v", err)
	}
	if result.EntitiesCreated != 1 {
		t.Fatalf("expected entity to be treated as create after target 410, got %d creates", result.EntitiesCreated)
	}
}

func TestImportBlueprintEntities_ReturnsCurrentSourceError(t *testing.T) {
	importer := NewImporter(api.NewClient(api.ClientOpts{}))
	currentSource := entitystream.BlueprintEntitySourceFunc(func(ctx context.Context, blueprintID string, yield func([]api.Entity) error) error {
		return errors.New("target unavailable")
	})
	desired := entitystream.EntityIterator(1, func(yield func(api.Entity) error) error {
		t.Fatal("desired iterator should not be consumed when current source fails")
		return nil
	})

	err := importer.ImportBlueprintEntities(
		context.Background(),
		"service",
		desired,
		currentSource,
		EntityStreamOptions{},
		&Result{},
		true,
		&EntityImportContext{},
		t.TempDir(),
	)
	if err == nil {
		t.Fatal("expected current source error")
	}
	if !strings.Contains(err.Error(), "service") || !strings.Contains(err.Error(), "target unavailable") {
		t.Fatalf("expected wrapped current source error, got %v", err)
	}
}

func TestImportBlueprintEntities_ReturnsDesiredIteratorError(t *testing.T) {
	importer := NewImporter(api.NewClient(api.ClientOpts{}))
	currentSource := entitystream.BlueprintEntitySourceFunc(func(ctx context.Context, blueprintID string, yield func([]api.Entity) error) error {
		return nil
	})
	wantErr := errors.New("desired failed")
	desired := entitystream.PageIterator(func(ctx context.Context, yield func([]api.Entity) error) error {
		return wantErr
	})

	err := importer.ImportBlueprintEntities(
		context.Background(),
		"service",
		desired,
		currentSource,
		EntityStreamOptions{},
		&Result{},
		false,
		&EntityImportContext{},
		t.TempDir(),
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected desired iterator error, got %v", err)
	}
}

func TestImportEntitiesFromStream_UserEntitiesNeverSendStatus(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "export.json")
	content := `{
  "entities": [
    {"identifier":"alice@example.com","blueprint":"_user","properties":{"status":"Active","port_role":"Member"},"relations":{"okta":"o-1"}}
  ]
}`
	if err := os.WriteFile(inputPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write export: %v", err)
	}

	var queries []string
	var mu sync.Mutex
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if authHandler(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/blueprints":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": []map[string]interface{}{
				{"identifier": "_user", "relations": map[string]interface{}{"okta": map[string]interface{}{"target": "oktaUser"}}},
			}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities-count"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "count": 0})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities"):
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "entities": []interface{}{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/entities/bulk"):
			var body struct {
				Entities []map[string]interface{} `json:"entities"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			for _, e := range body.Entities {
				if props, _ := e["properties"].(map[string]interface{}); props != nil {
					if _, ok := props["status"]; ok {
						t.Errorf("_user status must never be sent, got %v", props)
					}
				}
			}
			upsert := r.URL.Query().Get("upsert")
			mu.Lock()
			queries = append(queries, r.URL.RawQuery)
			mu.Unlock()
			if upsert != "true" {
				json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []map[string]interface{}{
					{"identifier": "alice@example.com", "statusCode": 409, "message": "exists"},
				}})
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []interface{}{}})
		default:
			http.NotFound(w, r)
		}
	})

	importer := NewImporter(client)
	if err := importer.ImportEntitiesFromStream(context.Background(), inputPath, Options{}, &Result{}, false); err != nil {
		t.Fatalf("ImportEntitiesFromStream error: %v", err)
	}

	sawUpsert := false
	for _, q := range queries {
		if strings.Contains(q, "upsert=true") {
			sawUpsert = true
			if !strings.Contains(q, "merge=true") {
				t.Errorf("_user upserts must merge so existing status is kept, got %q", q)
			}
		}
	}
	if !sawUpsert {
		t.Fatalf("expected conflict/relation upserts, got %v", queries)
	}
}

func TestImportEntities_UserEntitiesNeverSendStatus(t *testing.T) {
	var queries []string
	var mu sync.Mutex
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if authHandler(w, r) {
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/blueprints":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": []map[string]interface{}{
				{"identifier": "_user", "relations": map[string]interface{}{"okta": map[string]interface{}{"target": "oktaUser"}}},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/blueprints/_user/entities/bulk":
			var body struct {
				Entities []map[string]interface{} `json:"entities"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			for _, e := range body.Entities {
				props, _ := e["properties"].(map[string]interface{})
				if status, sent := props["status"]; sent {
					t.Errorf("_user status must never be sent, got %v", status)
				}
			}
			mu.Lock()
			queries = append(queries, r.URL.RawQuery)
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []interface{}{}})
		default:
			http.NotFound(w, r)
		}
	})

	entities := []api.Entity{{
		"identifier": "alice@example.com", "blueprint": "_user",
		"properties": map[string]interface{}{"status": "Active", "port_role": "Member"},
		"relations":  map[string]interface{}{"okta": "o-1"},
	}}
	if err := NewImporter(client).ImportEntities(context.Background(), entities, false, &Result{}); err != nil {
		t.Fatalf("ImportEntities error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 2 {
		t.Fatalf("expected a create and a relations upsert, got %v", queries)
	}
	if !strings.Contains(queries[1], "upsert=true") || !strings.Contains(queries[1], "merge=true") {
		t.Errorf("_user relation upserts must merge so existing status is kept, got %q", queries[1])
	}
}

func TestImportEntitiesFromStream_ExistingUserEntities(t *testing.T) {
	inputPath := filepath.Join(t.TempDir(), "export.json")
	content := `{
  "entities": [
    {"identifier":"alice@example.com","blueprint":"_user","properties":{"status":"Active","port_role":"Member"}}
  ]
}`
	if err := os.WriteFile(inputPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write export: %v", err)
	}

	tests := []struct {
		name       string
		targetRole string
		wantWrites bool
	}{
		{"status-only difference is skipped", "Member", false},
		{"property change is upserted without status", "Admin", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var queries []string
			_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if authHandler(w, r) {
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/blueprints":
					json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": []map[string]interface{}{{"identifier": "_user"}}})
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities-count"):
					json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "count": 1})
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/entities"):
					json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "entities": []map[string]interface{}{{
						"identifier": "alice@example.com", "blueprint": "_user",
						"properties": map[string]interface{}{"status": "Staged", "port_role": tt.targetRole},
					}}})
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/entities/bulk"):
					var body struct {
						Entities []map[string]interface{} `json:"entities"`
					}
					json.NewDecoder(r.Body).Decode(&body)
					for _, e := range body.Entities {
						props, _ := e["properties"].(map[string]interface{})
						if status, sent := props["status"]; sent {
							t.Errorf("_user status must never be sent, got %v", status)
						}
					}
					mu.Lock()
					queries = append(queries, r.URL.RawQuery)
					mu.Unlock()
					if r.URL.Query().Get("upsert") != "true" {
						json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []map[string]interface{}{
							{"identifier": "alice@example.com", "statusCode": 409, "message": "exists"},
						}})
						return
					}
					json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "errors": []interface{}{}})
				default:
					http.NotFound(w, r)
				}
			})

			importer := NewImporter(client)
			if err := importer.ImportEntitiesFromStream(context.Background(), inputPath, Options{}, &Result{}, false); err != nil {
				t.Fatalf("ImportEntitiesFromStream error: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			if !tt.wantWrites {
				if len(queries) != 0 {
					t.Errorf("expected no writes for an unchanged user, got %v", queries)
				}
				return
			}
			sawUpsert := false
			for _, q := range queries {
				if strings.Contains(q, "upsert=true") {
					sawUpsert = true
					if !strings.Contains(q, "merge=true") {
						t.Errorf("_user upserts must merge so existing status is kept, got %q", q)
					}
				}
			}
			if !sawUpsert {
				t.Errorf("expected the changed user to be upserted, got %v", queries)
			}
		})
	}
}
