package factory

import (
	"encoding/json"
	"reflect"
	"testing"
)

func toJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertQuery(t *testing.T, preset Preset, want string) {
	t.Helper()
	var wantJSON any
	if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
		t.Fatal(err)
	}
	if got := toJSON(t, preset.Query); !reflect.DeepEqual(got, wantJSON) {
		t.Errorf("%s query:\n got %v\nwant %v", preset.Identifier, got, wantJSON)
	}
}

func TestCallerPresetsUseDynamicUserContext(t *testing.T) {
	presets := Subject{}.Presets()
	want := map[string]string{
		"waiting_for_me": `{
			"combinator": "and",
			"rules": [
				{"combinator": "or", "rules": [
					{"property": "waiting_on_user_ids", "operator": "contains", "value": {"context": "user", "property": "$identifier"}},
					{"property": "waiting_on_team_ids", "operator": "containsAny", "value": {"context": "userTeams", "property": "$identifier"}}
				]},
				{"property": "state", "operator": "in", "value": ["awaiting_input", "failed"]}
			]
		}`,
		"active_work": `{
			"combinator": "and",
			"rules": [
				{"combinator": "or", "rules": [
					{"property": "waiting_on_user_ids", "operator": "contains", "value": {"context": "user", "property": "$identifier"}},
					{"property": "assignee_id", "operator": "=", "value": {"context": "user", "property": "$identifier"}},
					{"property": "requested_by_id", "operator": "=", "value": {"context": "user", "property": "$identifier"}}
				]},
				{"property": "state", "operator": "in", "value": ["queued", "awaiting_input", "running", "failed"]}
			]
		}`,
		"past_work": `{
			"combinator": "and",
			"rules": [
				{"combinator": "or", "rules": [
					{"property": "assignee_id", "operator": "=", "value": {"context": "user", "property": "$identifier"}},
					{"property": "requested_by_id", "operator": "=", "value": {"context": "user", "property": "$identifier"}}
				]},
				{"property": "state", "operator": "in", "value": ["done", "cancelled"]}
			]
		}`,
	}
	if len(presets) != len(want) {
		t.Fatalf("want %d presets, got %d", len(want), len(presets))
	}
	for _, p := range presets {
		assertQuery(t, p, want[p.Identifier])
	}
}

func TestFactoryWorkPresetsFilterByStateOnly(t *testing.T) {
	presets := FactoryWorkPresets()
	want := map[string]string{
		"active_work": `{"combinator": "and", "rules": [{"property": "state", "operator": "in", "value": ["queued", "awaiting_input", "running", "failed"]}]}`,
		"past_work":   `{"combinator": "and", "rules": [{"property": "state", "operator": "in", "value": ["done", "cancelled"]}]}`,
	}
	if len(presets) != len(want) {
		t.Fatalf("want %d presets, got %d", len(want), len(presets))
	}
	for _, p := range presets {
		assertQuery(t, p, want[p.Identifier])
	}
}

func TestSubjectPresetsUseLiteralValues(t *testing.T) {
	presets := Subject{Identifier: "a@b.io", Teams: []string{"t1"}}.Presets()
	rules := toJSON(t, presets[0].Query).(map[string]any)["rules"].([]any)[0].(map[string]any)["rules"].([]any)
	if v := rules[0].(map[string]any)["value"]; v != "a@b.io" {
		t.Errorf("user value = %v", v)
	}
	if v := rules[1].(map[string]any)["value"]; !reflect.DeepEqual(v, []any{"t1"}) {
		t.Errorf("teams value = %v", v)
	}
	assertQuery(t, presets[1], `{
		"combinator": "and",
		"rules": [
			{"combinator": "or", "rules": [
				{"property": "waiting_on_user_ids", "operator": "contains", "value": "a@b.io"},
				{"property": "assignee_id", "operator": "=", "value": "a@b.io"},
				{"property": "requested_by_id", "operator": "=", "value": "a@b.io"}
			]},
			{"property": "state", "operator": "in", "value": ["queued", "awaiting_input", "running", "failed"]}
		]
	}`)
}

func TestDecisionBody(t *testing.T) {
	input := PendingInput{
		StageRun:   "item-1",
		Checkpoint: "approved",
		Schema: InputSchema{Properties: map[string]InputProperty{
			"review": {ReadOnly: true},
			"notes":  {},
			"reason": {},
			"empty":  {},
		}},
	}
	got := NewDecisionBody(input, "reject", map[string]string{
		"review": "should be dropped",
		"notes":  "please fix",
		"reason": "tests",
		"empty":  "",
	})
	want := DecisionBody{
		Button:     "reject",
		StageRun:   "item-1",
		Checkpoint: "approved",
		Notes:      "please fix",
		Fields:     map[string]string{"reason": "tests"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}

	if got := NewDecisionBody(input, "approve", map[string]string{"review": "x"}); got.Fields != nil {
		t.Errorf("fields should be omitted when nothing is answered, got %v", got.Fields)
	}
}

func TestFieldOrder(t *testing.T) {
	s := InputSchema{
		Properties: map[string]InputProperty{"b": {}, "a": {}, "notes": {}, "review": {}},
		Order:      []string{"review", "notes", "missing"},
	}
	if got, want := s.FieldOrder(), []string{"review", "notes", "a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestFirstName(t *testing.T) {
	for title, want := range map[string]string{"Dor Meiri": "Dor", "Cher": "Cher", "": ""} {
		if got := (User{Title: title}).FirstName(); got != want {
			t.Errorf("FirstName(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestToWorkItem(t *testing.T) {
	e := entity{
		Identifier: "wi-1",
		Title:      "Fix it",
		Properties: json.RawMessage(`{"state":"failed","source_url":null}`),
		Relations:  json.RawMessage(`{"stage":"bug.fix","factory_line":"bug"}`),
	}
	item, err := e.toWorkItem()
	if err != nil {
		t.Fatal(err)
	}
	if item.State != StateFailed || item.Stage != "bug.fix" || item.Line != "bug" || item.SourceURL != "" {
		t.Errorf("got %+v", item)
	}

	if _, err := (entity{Identifier: "x"}).toWorkItem(); err != nil {
		t.Errorf("an entity without properties should decode: %v", err)
	}
}

func TestToWorkItemRejectsMalformedFields(t *testing.T) {
	for name, e := range map[string]entity{
		"wrong property type": {Identifier: "a", Properties: json.RawMessage(`{"state":5}`)},
		"wrong relation type": {Identifier: "c", Relations: json.RawMessage(`{"stage":["a"]}`)},
	} {
		if _, err := e.toWorkItem(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestEnumOptions(t *testing.T) {
	p := InputProperty{Enum: []json.RawMessage{json.RawMessage(`"low"`), json.RawMessage(`2`)}}
	if got, want := p.EnumOptions(), []string{"low", "2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRequestBodies(t *testing.T) {
	for want, body := range map[string]any{
		`{"do_it_myself":false}`: retryBody{},
		`{}`:                     takeOverBody{},
		`{"guidance":"use v2"}`:  takeOverBody{Guidance: "use v2"},
	} {
		got, err := json.Marshal(body)
		if err != nil || string(got) != want {
			t.Errorf("got %s (%v), want %s", got, err, want)
		}
	}
}

func TestEmptyQueryKeepsRulesArray(t *testing.T) {
	got, err := json.Marshal(Query{Combinator: "and", Rules: []Node{}})
	if err != nil || string(got) != `{"combinator":"and","rules":[]}` {
		t.Errorf("got %s (%v)", got, err)
	}
}
