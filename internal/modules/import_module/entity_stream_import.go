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

// forEachCreateLevel calls create for each group of entities that can be created together, parents first.
// The level is nil, meaning all entities, unless the blueprint has a required relation to itself.
func forEachCreateLevel(
	blueprintID string,
	required map[string]string,
	forEachEntity func(yield func(api.Entity) error) error,
	create func(level map[string]bool) error,
) error {
	index := newSelfRequiredIndex(blueprintID, required)
	if index == nil {
		return create(nil)
	}
	if err := forEachEntity(func(entity api.Entity) error {
		index.add(entity)
		return nil
	}); err != nil {
		return err
	}
	for _, level := range index.levels() {
		if err := create(level); err != nil {
			return err
		}
	}
	return nil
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
	var tempFiles []string
	cleanup := func() {
		for _, path := range tempFiles {
			os.Remove(path)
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
	changedPath := changedFile.Name()
	tempFiles = append(tempFiles, changedPath)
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

	phase := &entityPhase{
		progress: &phaseProgress{name: "Entities Phase 1", total: changedCount},
		result:   result,
		required: importCtx.RequiredRelations,
		queue:    newRelationQueue(),
	}
	i.reportProgress(phase.progress.name, 0, changedCount)
	createErr := forEachCreateLevel(blueprintID, importCtx.RequiredRelations[blueprintID], func(yield func(api.Entity) error) error {
		return forEachPartitionEntity(ctx, changedPath, yield)
	}, func(level map[string]bool) error {
		return i.processEntityFile(ctx, blueprintID, changedPath, level, phase)
	})

	// Relation phases wait for every blueprint, so only what they need is kept, on disk.
	created, createdErr := writeQueuedEntities(ctx, changedPath, phase.queue.created, tempDir)
	existing, existingErr := writeQueuedEntities(ctx, changedPath, phase.queue.existing, tempDir)
	tempFiles = append(tempFiles, created.path, existing.path)
	os.Remove(changedPath)
	queueErr := errors.Join(createdErr, existingErr)

	relationTotal := created.count + existing.count
	if relationTotal == 0 && queueErr == nil {
		return noRelationPhase, createErr
	}
	relationPhaseOwnsCleanup = true
	return func() error {
		defer cleanup()
		progress := &phaseProgress{name: "Entities Phase 2 (relations)", total: relationTotal}
		i.reportProgress(progress.name, 0, relationTotal)
		// Created entities were counted in Phase 1.
		return errors.Join(
			queueErr,
			i.processEntityFile(ctx, blueprintID, created.path, nil, &entityPhase{progress: progress}),
			i.processEntityFile(ctx, blueprintID, existing.path, nil, &entityPhase{progress: progress, result: result, required: importCtx.RequiredRelations}),
		)
	}, createErr
}

type queuedEntities struct {
	path  string // empty when there are none
	count int
}

// On an error, the entities written so far are still returned.
func writeQueuedEntities(ctx context.Context, sourcePath string, ids map[string]bool, tempDir string) (queued queuedEntities, err error) {
	if len(ids) == 0 {
		return queued, nil
	}
	file, err := os.CreateTemp(tempDir, "relations-*.jsonl")
	if err != nil {
		return queued, err
	}
	defer func() {
		err = errors.Join(err, file.Close())
	}()
	queued.path = file.Name()
	encoder := json.NewEncoder(file)
	err = forEachPartitionEntity(ctx, sourcePath, func(entity api.Entity) error {
		if id, _ := entity["identifier"].(string); !ids[id] {
			return nil
		}
		queued.count++
		return encoder.Encode(entity)
	})
	return queued, err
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

// processEntityFile sends the entities of a one-blueprint file in batches; only limits it to those identifiers.
func (i *Importer) processEntityFile(ctx context.Context, blueprintID, path string, only map[string]bool, phase *entityPhase) error {
	if path == "" {
		return nil
	}
	var batch []api.Entity
	flush := func() {
		if len(batch) > 0 {
			i.processBulkChunk(ctx, blueprintID, batch, phase)
			batch = nil
		}
	}
	err := forEachPartitionEntity(ctx, path, func(entity api.Entity) error {
		if id, _ := entity["identifier"].(string); only != nil && !only[id] {
			return nil
		}
		batch = append(batch, entity)
		if len(batch) >= EntityBulkBatchSize {
			flush()
		}
		return nil
	})
	flush()
	return err
}
