package createfromcommand

import (
	"context"
	"fmt"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
)

type UseCase struct {
	creator  tripCreator
	commands commandRepository
	tx       txManager
}

func New(creator tripCreator, commands commandRepository, tx txManager) *UseCase {
	return &UseCase{creator: creator, commands: commands, tx: tx}
}

// Execute создаёт поездку по команде ровно один раз на command_id.
// Повторная доставка возвращает trip.ErrCommandAlreadyProcessed, и поездка не создаётся.
func (u *UseCase) Execute(ctx context.Context, in model.CreateTripCommandInput) (trip.Trip, error) {
	var created trip.Trip

	err := u.tx.Do(ctx, func(ctx context.Context) error {
		processed, err := u.commands.Exists(ctx, in.CommandID)
		if err != nil {
			return fmt.Errorf("check processed command: %w", err)
		}
		if processed {
			return trip.ErrCommandAlreadyProcessed
		}

		t, err := u.creator.Execute(ctx, in.Trip)
		if err != nil {
			return fmt.Errorf("create trip: %w", err)
		}

		if err := u.commands.Save(ctx, in.CommandID, t.ID); err != nil {
			return fmt.Errorf("save processed command: %w", err)
		}

		created = t

		return nil
	})
	if err != nil {
		return trip.Trip{}, err
	}

	return created, nil
}
