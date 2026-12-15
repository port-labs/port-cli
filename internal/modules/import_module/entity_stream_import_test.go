package import_module

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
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
