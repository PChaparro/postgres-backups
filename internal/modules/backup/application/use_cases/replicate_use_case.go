package use_cases

import (
	"context"

	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
)

// ReplicateUseCase repairs one committed run across replica targets.
type ReplicateUseCase struct {
	source       sharedDefinitions.ObjectStore
	sourcePrefix string
	replicas     []ReplicaTarget
}

// NewReplicateUseCaseArgs holds the boundaries for ReplicateUseCase.
type NewReplicateUseCaseArgs struct {
	// Source is the committed primary store.
	Source sharedDefinitions.ObjectStore

	// SourcePrefix is the primary target's object namespace.
	SourcePrefix string

	// Replicas are the selected replica targets.
	Replicas []ReplicaTarget
}

// NewReplicateUseCase builds a run repair use case.
func NewReplicateUseCase(args NewReplicateUseCaseArgs) *ReplicateUseCase {
	return &ReplicateUseCase{
		source:       args.Source,
		sourcePrefix: args.SourcePrefix,
		replicas:     args.Replicas,
	}
}

// Execute copies missing objects for one run.
func (useCase *ReplicateUseCase) Execute(
	ctx context.Context,
	request backupDTO.ReplicateRequest,
) (backupDTO.ReplicateRunResult, error) {
	return ReplicateRun(ctx, ReplicateRunArgs{
		RunID:        request.RunID,
		SourcePrefix: useCase.sourcePrefix,
		Source:       useCase.source,
		Targets:      useCase.replicas,
		DryRun:       request.DryRun,
		Concurrency:  request.Concurrency,
	})
}
