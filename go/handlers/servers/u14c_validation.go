package servers

import (
	"context"
	"fmt"

	"go.laravel.com/date"

	"app/internal/serverops"
	"app/models"
)

// U14cValidation is the "Validate and configure" dialog of the server page
// (App\Livewire\Server\ValidateAndInstall): the checkpoints that the queued job
// has reached and why the last run failed.
type U14cValidation struct {
	Checkpoints []serverops.Checkpoint `json:"checkpoints"`
	Running     bool                   `json:"running"`
	Complete    bool                   `json:"complete"`
	Message     string                 `json:"message"`
}

// u14cValidation reads the progress of the job. A server that no job touched
// lately shows its stored state: all steps passed when it is functional.
func u14cValidation(ctx context.Context, server *models.Server) (U14cValidation, error) {
	progress, found, err := serverops.ProgressStore{ServerID: server.ID}.Load(ctx)
	if err != nil {
		return U14cValidation{}, fmt.Errorf("read the validation of server %d: %w", server.ID, err)
	}
	if !found {
		progress = serverops.Progress{Checkpoints: serverops.NewCheckpoints()}
		if server.IsFunctional() {
			for index := range progress.Checkpoints {
				progress.Checkpoints[index].Status = serverops.CheckpointSuccess
			}
		}
	}

	validation := U14cValidation{
		Checkpoints: progress.Checkpoints,
		Running:     found && progress.Running(date.Now(ctx)),
		Complete:    progress.Complete(),
	}
	if !validation.Running && !validation.Complete {
		validation.Message = serverops.PlainMessage(u15bOptionalText(server.ValidationLogs))
	}

	return validation, nil
}
