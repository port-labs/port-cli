package import_module

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/port-labs/port-cli/internal/api"
	entitystream "github.com/port-labs/port-cli/internal/modules/entity_stream"
)

type entityPartition struct {
	Blueprint string
	Path      string
}

type entityPartitionWriter struct {
	file    *os.File
	encoder *json.Encoder
}

type entityPartitions struct {
	dir   string
	files map[string]*entityPartitionWriter
	paths map[string]string
}

func newEntityPartitions() (*entityPartitions, error) {
	dir, err := os.MkdirTemp("", "port-cli-import-entities-*")
	if err != nil {
		return nil, err
	}
	return &entityPartitions{
		dir:   dir,
		files: make(map[string]*entityPartitionWriter),
		paths: make(map[string]string),
	}, nil
}

func (p *entityPartitions) write(entity api.Entity) error {
	bpID, _ := entity["blueprint"].(string)
	if bpID == "" {
		return nil
	}
	writer, ok := p.files[bpID]
	if !ok {
		path := filepath.Join(p.dir, fmt.Sprintf("%s.jsonl", safePartitionName(bpID)))
		file, err := os.Create(path)
		if err != nil {
			return err
		}
		writer = &entityPartitionWriter{file: file, encoder: json.NewEncoder(file)}
		p.files[bpID] = writer
		p.paths[bpID] = path
	}
	if err := writer.encoder.Encode(entity); err != nil {
		return err
	}
	return nil
}

func (p *entityPartitions) close() error {
	var err error
	for _, writer := range p.files {
		if closeErr := writer.file.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	return err
}

func (p *entityPartitions) cleanup() error {
	return os.RemoveAll(p.dir)
}

func (p *entityPartitions) list() []entityPartition {
	result := make([]entityPartition, 0, len(p.paths))
	for bpID, path := range p.paths {
		result = append(result, entityPartition{
			Blueprint: bpID,
			Path:      path,
		})
	}
	sort.Slice(result, func(a, b int) bool { return result[a].Blueprint < result[b].Blueprint })
	return result
}

func safePartitionName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "entities"
	}
	return b.String()
}

func partitionEntities(inputPath string, opts Options) (*entityPartitions, error) {
	partitions, err := newEntityPartitions()
	if err != nil {
		return nil, err
	}
	loader := NewStreamLoader()
	deepSet := make(map[string]bool, len(opts.ExcludeBlueprints))
	for _, id := range opts.ExcludeBlueprints {
		deepSet[id] = true
	}
	err = loader.ForEachEntity(inputPath, func(entity api.Entity) error {
		bpID, _ := entity["blueprint"].(string)
		if bpID == "" {
			return nil
		}
		if opts.SkipSystemBlueprints && strings.HasPrefix(bpID, "_") {
			return nil
		}
		if deepSet[bpID] {
			return nil
		}
		return partitions.write(entity)
	})
	if closeErr := partitions.close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		partitions.cleanup()
		return nil, err
	}
	return partitions, nil
}

func forEachPartitionEntity(ctx context.Context, path string, yield func(api.Entity) error) error {
	return entitystream.ForEachEntity(ctx, entitystream.JSONLPageIterator(path, EntityBulkBatchSize), yield)
}

// EntityImportContext holds target blueprint metadata used by entity imports.
type EntityImportContext struct {
	InheritedOwnershipBlueprints map[string]bool
	// Blueprint -> required relation -> target; Port rejects entities sent without these.
	RequiredRelations map[string]map[string]string
}

// NewEntityImportContext prepares the target-side metadata used by blueprint-scoped entity imports.
func (i *Importer) NewEntityImportContext(ctx context.Context) *EntityImportContext {
	inheritedOwnershipBPs, requiredRelations := i.detectInheritedOwnershipBlueprints(ctx)
	return &EntityImportContext{
		InheritedOwnershipBlueprints: inheritedOwnershipBPs,
		RequiredRelations:            requiredRelations,
	}
}

type BlueprintEntities struct {
	Blueprint string
	Entities  entitystream.PageIterator
}

func orderByRequiredRelations(ids []string, requiredRelations map[string]map[string]string) []string {
	present := make(map[string]bool, len(ids))
	for _, id := range ids {
		present[id] = true
	}

	ordered := make([]string, 0, len(ids))
	visited := make(map[string]bool, len(ids))
	var visit func(id string)
	visit = func(id string) {
		if visited[id] {
			return
		}
		visited[id] = true
		targets := make([]string, 0, len(requiredRelations[id]))
		for _, target := range requiredRelations[id] {
			targets = append(targets, target)
		}
		sort.Strings(targets)
		for _, target := range targets {
			if present[target] {
				visit(target)
			}
		}
		ordered = append(ordered, id)
	}
	for _, id := range ids {
		visit(id)
	}
	return ordered
}

// Port rejects an entity whose required parent does not exist yet, even within one bulk request.
type selfRequiredIndex struct {
	relations []string
	parents   map[string][]string
}

func newSelfRequiredIndex(blueprintID string, required map[string]string) *selfRequiredIndex {
	var relations []string
	for name, target := range required {
		if target == blueprintID {
			relations = append(relations, name)
		}
	}
	if len(relations) == 0 {
		return nil
	}
	return &selfRequiredIndex{relations: relations, parents: make(map[string][]string)}
}

func (x *selfRequiredIndex) add(entity api.Entity) {
	id, _ := entity["identifier"].(string)
	relations, _ := entity["relations"].(map[string]interface{})
	var parents []string
	for _, name := range x.relations {
		switch value := relations[name].(type) {
		case string:
			parents = append(parents, value)
		case []interface{}:
			for _, item := range value {
				if parent, ok := item.(string); ok {
					parents = append(parents, parent)
				}
			}
		}
	}
	x.parents[id] = parents
}

// Required entities that were not added are expected to exist already; cycles are cut.
func (x *selfRequiredIndex) levels() []map[string]bool {
	depth := make(map[string]int, len(x.parents))
	visiting := make(map[string]bool)
	var visit func(id string) int
	visit = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		if visiting[id] {
			return -1
		}
		visiting[id] = true
		d := 0
		for _, parent := range x.parents[id] {
			if _, added := x.parents[parent]; added && parent != id {
				d = max(d, visit(parent)+1)
			}
		}
		visiting[id] = false
		depth[id] = d
		return d
	}

	// Sorted so that where a cycle is cut does not depend on map iteration order.
	ids := make([]string, 0, len(x.parents))
	for id := range x.parents {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var levels []map[string]bool
	for _, id := range ids {
		d := visit(id)
		for len(levels) <= d {
			levels = append(levels, make(map[string]bool))
		}
		levels[d][id] = true
	}
	return levels
}

func hasOptionalRelations(entity api.Entity, required map[string]string) bool {
	relations, _ := entity["relations"].(map[string]interface{})
	for name := range relations {
		if _, ok := required[name]; !ok {
			return true
		}
	}
	return false
}

func stripOptionalRelations(entity api.Entity, required map[string]string) api.Entity {
	stripped := StripEntityRelations(entity)
	relations, _ := entity["relations"].(map[string]interface{})
	kept := make(map[string]interface{})
	for name := range required {
		if value, ok := relations[name]; ok && value != nil {
			kept[name] = value
		}
	}
	if len(kept) > 0 {
		stripped["relations"] = kept
	}
	return stripped
}

// EntityStreamOptions controls blueprint-scoped entity import from any iterator.
type EntityStreamOptions struct {
	IncludeRuleResults bool
	EntityIDs          []string
	OnEntitySkipped    func(api.Entity)
}

func entityStreamOptionsFromImportOptions(opts Options) EntityStreamOptions {
	return EntityStreamOptions{
		IncludeRuleResults: opts.IncludeRuleResults,
	}
}

func (i *Importer) ImportEntitiesFromStream(ctx context.Context, inputPath string, opts Options, result *Result, dryRun bool) error {
	partitions, err := partitionEntities(inputPath, opts)
	if err != nil {
		return err
	}
	defer partitions.cleanup()

	var blueprints []BlueprintEntities
	for _, partition := range partitions.list() {
		blueprints = append(blueprints, BlueprintEntities{
			Blueprint: partition.Blueprint,
			Entities:  entitystream.JSONLPageIterator(partition.Path, EntityBulkBatchSize),
		})
	}
	return i.ImportEntitiesOfBlueprints(ctx, blueprints, entitystream.FromAPI(i.client), entityStreamOptionsFromImportOptions(opts), result, dryRun, nil, partitions.dir)
}

// Optional relations are set last because they can reference blueprints imported later.
func (i *Importer) ImportEntitiesOfBlueprints(
	ctx context.Context,
	blueprints []BlueprintEntities,
	currentSource entitystream.BlueprintEntitySource,
	opts EntityStreamOptions,
	result *Result,
	dryRun bool,
	importCtx *EntityImportContext,
	tempDir string,
) error {
	if importCtx == nil {
		importCtx = i.NewEntityImportContext(ctx)
	}
	byBlueprint := make(map[string]BlueprintEntities, len(blueprints))
	ids := make([]string, 0, len(blueprints))
	for _, bp := range blueprints {
		byBlueprint[bp.Blueprint] = bp
		ids = append(ids, bp.Blueprint)
	}

	// Queued relation phases still run after a failure, for entities already created and to remove temporary files.
	var errs []error
	var phased []string
	var relationPhases []func() error
	for _, id := range orderByRequiredRelations(ids, importCtx.RequiredRelations) {
		relationPhase, err := i.importBlueprintEntities(ctx, id, byBlueprint[id].Entities, currentSource, opts, result, dryRun, importCtx, tempDir)
		if relationPhase != nil {
			phased = append(phased, id)
			relationPhases = append(relationPhases, relationPhase)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("entities %s: %w", id, err))
			break
		}
	}
	for idx, relationPhase := range relationPhases {
		if err := relationPhase(); err != nil {
			errs = append(errs, fmt.Errorf("entity relations %s: %w", phased[idx], err))
		}
	}
	return errors.Join(errs...)
}

// ImportBlueprintEntities imports one blueprint's desired entities from a page iterator.
func (i *Importer) ImportBlueprintEntities(
	ctx context.Context,
	blueprintID string,
	desired entitystream.PageIterator,
	currentSource entitystream.BlueprintEntitySource,
	opts EntityStreamOptions,
	result *Result,
	dryRun bool,
	importCtx *EntityImportContext,
	tempDir string,
) error {
	relationPhase, err := i.importBlueprintEntities(ctx, blueprintID, desired, currentSource, opts, result, dryRun, importCtx, tempDir)
	if relationPhase == nil {
		return err
	}
	// Entities created before a Phase 1 failure still get their relations.
	if relErr := relationPhase(); relErr != nil {
		return errors.Join(err, relErr)
	}
	return err
}

// The returned relation phase is non-nil even with an error if entities may already exist.
func (i *Importer) importBlueprintEntities(
	ctx context.Context,
	blueprintID string,
	desired entitystream.PageIterator,
	currentSource entitystream.BlueprintEntitySource,
	opts EntityStreamOptions,
	result *Result,
	dryRun bool,
	importCtx *EntityImportContext,
	tempDir string,
) (func() error, error) {
	noRelationPhase := func() error { return nil }
	if blueprintID == "" {
		return noRelationPhase, nil
	}
	if importCtx == nil {
		importCtx = i.NewEntityImportContext(ctx)
	}
	currentMap, err := entitystream.CurrentMap(ctx, currentSource, blueprintID)
	if err != nil {
		if strings.Contains(err.Error(), "410 Gone") {
			currentMap = make(map[string]api.Entity)
		} else {
			return nil, err
		}
	}

	ownTempDir := tempDir == ""
	if ownTempDir {
		tempDir, err = os.MkdirTemp("", "port-cli-import-entities-*")
		if err != nil {
			return nil, err
		}
	}
	changedPath := ""
	cleanup := func() {
		if changedPath != "" {
			os.Remove(changedPath)
		}
		if ownTempDir {
			os.RemoveAll(tempDir)
		}
	}
	relationPhaseOwnsCleanup := false
	defer func() {
		if !relationPhaseOwnsCleanup {
			cleanup()
		}
	}()

	changedFile, err := os.CreateTemp(tempDir, safePartitionName(blueprintID)+"-changed-*.jsonl")
	if err != nil {
		return nil, err
	}
	changedPath = changedFile.Name()
	changedEncoder := json.NewEncoder(changedFile)
	changedCount := 0
	entityIDFilter := stringSet(opts.EntityIDs)

	err = entitystream.ForEachEntity(ctx, desired, func(entity api.Entity) error {
		bpID, _ := entity["blueprint"].(string)
		entityID, _ := entity["identifier"].(string)
		if bpID == "" || entityID == "" {
			return nil
		}
		if bpID != blueprintID {
			return nil
		}
		if len(entityIDFilter) > 0 && !entityIDFilter[entityID] {
			return nil
		}
		if isProtectedBlueprint(bpID, opts.IncludeRuleResults) {
			return nil
		}
		ignoreFields := []string{"createdBy", "updatedBy", "createdAt", "updatedAt", "id"}
		if importCtx.InheritedOwnershipBlueprints[bpID] {
			entity = withoutTeam(entity)
			ignoreFields = append(ignoreFields, "team")
		}
		currentEntity, exists := currentMap[entityID]
		if bpID == "_user" {
			entity = withoutUserStatus(entity)
			currentEntity = keptByUserMerge(entity, currentEntity)
		}
		if exists && resourcesEqual(entity, currentEntity, ignoreFields) {
			if opts.OnEntitySkipped != nil {
				opts.OnEntitySkipped(entity)
			}
			return nil
		}
		if dryRun {
			if exists {
				result.EntitiesUpdated++
			} else {
				result.EntitiesCreated++
			}
			return nil
		}
		changedCount++
		return changedEncoder.Encode(entity)
	})
	if closeErr := changedFile.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if dryRun || changedCount == 0 {
		return noRelationPhase, nil
	}

	i.reportProgress("Entities Phase 1", 0, changedCount)
	processedCount := 0
	var progressMu sync.Mutex
	successfulEntities := make(map[string]bool)
	var successMu sync.Mutex
	required := importCtx.RequiredRelations[blueprintID]
	levels := []map[string]bool{nil}
	if index := newSelfRequiredIndex(blueprintID, required); index != nil {
		if err := forEachPartitionEntity(ctx, changedPath, func(entity api.Entity) error {
			index.add(entity)
			return nil
		}); err != nil {
			return nil, err
		}
		levels = index.levels()
	}

	relationPhaseOwnsCleanup = true
	relationPhase := func() error {
		defer cleanup()
		relationCount, err := countSuccessfulRelationEntities(ctx, changedPath, required, successfulEntities, &successMu)
		if err != nil {
			return err
		}
		if relationCount == 0 {
			return nil
		}
		i.reportProgress("Entities Phase 2 (relations)", 0, relationCount)
		phase2Count := 0
		var phase2ProgressMu sync.Mutex
		return i.processChangedEntityFile(ctx, changedPath, true, nil, required, nil, successfulEntities, &successMu, "Entities Phase 2 (relations)", relationCount, &phase2Count, &phase2ProgressMu)
	}
	for _, level := range levels {
		if err := i.processChangedEntityFile(ctx, changedPath, false, level, required, result, successfulEntities, &successMu, "Entities Phase 1", changedCount, &processedCount, &progressMu); err != nil {
			return relationPhase, err
		}
	}
	return relationPhase, nil
}

func stringSet(values []string) map[string]bool {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

func (i *Importer) processChangedEntityFile(
	ctx context.Context,
	path string,
	withRelations bool,
	only map[string]bool,
	requiredRelations map[string]string,
	result *Result,
	successfulEntities map[string]bool,
	successMu *sync.Mutex,
	phaseName string,
	total int,
	processedCount *int,
	progressMu *sync.Mutex,
) error {
	batches := make(map[string][]api.Entity)
	// Only entities with optional relations need Phase 2; recording just those bounds memory.
	optionalInBatch := make(map[string]map[string]bool)
	flush := func(bpID string) {
		chunk := batches[bpID]
		if len(chunk) == 0 {
			return
		}
		var trackSuccess func(string) bool
		if !withRelations {
			ids := optionalInBatch[bpID]
			trackSuccess = func(id string) bool { return ids[id] }
		}
		i.processBulkChunk(ctx, bpID, chunk, withRelations, result, successfulEntities, trackSuccess, successMu, phaseName, total, processedCount, progressMu)
		batches[bpID] = nil
		optionalInBatch[bpID] = nil
	}
	err := forEachPartitionEntity(ctx, path, func(entity api.Entity) error {
		bpID, _ := entity["blueprint"].(string)
		entityID, _ := entity["identifier"].(string)
		if bpID == "" || entityID == "" {
			return nil
		}
		if only != nil && !only[entityID] {
			return nil
		}
		if withRelations {
			successMu.Lock()
			success := successfulEntities[fmt.Sprintf("%s:%s", bpID, entityID)]
			successMu.Unlock()
			if !success || !hasOptionalRelations(entity, requiredRelations) {
				return nil
			}
		} else {
			if hasOptionalRelations(entity, requiredRelations) {
				if optionalInBatch[bpID] == nil {
					optionalInBatch[bpID] = make(map[string]bool)
				}
				optionalInBatch[bpID][entityID] = true
			}
			entity = stripOptionalRelations(entity, requiredRelations)
		}
		batches[bpID] = append(batches[bpID], entity)
		if len(batches[bpID]) >= EntityBulkBatchSize {
			flush(bpID)
		}
		return nil
	})
	for bpID := range batches {
		flush(bpID)
	}
	return err
}

func countSuccessfulRelationEntities(ctx context.Context, path string, requiredRelations map[string]string, successfulEntities map[string]bool, successMu *sync.Mutex) (int, error) {
	count := 0
	err := forEachPartitionEntity(ctx, path, func(entity api.Entity) error {
		if !hasOptionalRelations(entity, requiredRelations) {
			return nil
		}
		bpID, _ := entity["blueprint"].(string)
		entityID, _ := entity["identifier"].(string)
		successMu.Lock()
		success := successfulEntities[fmt.Sprintf("%s:%s", bpID, entityID)]
		successMu.Unlock()
		if success {
			count++
		}
		return nil
	})
	return count, err
}
