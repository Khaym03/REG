package reception

import (
	"context"
	"fmt"
	"time"

	"github.com/Khaym03/REG/internal/common/decorator"
	"github.com/Khaym03/REG/internal/domain"
	"github.com/Khaym03/REG/internal/event"
	"github.com/Khaym03/REG/internal/repo"
	"github.com/sirupsen/logrus"
)

type ReceptionistCommand struct {
	Date                   DateRange
	ReceiveGuidesInTransit bool
}

type ReceptionistHandler decorator.CommandHandler[ReceptionistCommand]

type receptionistHandler struct {
	repo    repo.ReceptionRepository
	scraper ReceptionService

	eventBus event.Bus
}

func NewReceptionistHandler(
	repo repo.ReceptionRepository,
	scraper ReceptionService,
	logger *logrus.Entry,
	eventBus event.Bus,
) ReceptionistHandler {
	return decorator.ApplyCommandDecorators(
		&receptionistHandler{
			repo:     repo,
			scraper:  scraper,
			eventBus: eventBus,
		},
		logger,
	)
}

func (r *receptionistHandler) Handle(
	ctx context.Context,
	session Session,
	cmd ReceptionistCommand,
) error {

	r.eventBus.Emit(string(event.Reception), event.Empty{})

	now := time.Now()
	dates := domain.MonthlyDateRanges(cmd.Date.From, cmd.Date.To, now)

	for _, d := range dates {
		completed, err := r.repo.IsCompleted(ctx, d)
		if err != nil {
			return err
		}

		isNotCurrentMonth := d.From.Year() != now.Year() || d.From.Month() != now.Month()
		if completed && isNotCurrentMonth {
			continue
		}

		result, err := r.scraper.Receive(ctx, session, ReceptionOptions{
			Date:                   d,
			ReceiveGuidesInTransit: cmd.ReceiveGuidesInTransit,
		})
		if !isNotCurrentMonth {
			result.Completed = false
		}
		r.repo.SaveProgress(ctx, d, result)

		if err != nil {
			return fmt.Errorf(
				"receptionist failed for range %s - %s: %w",
				d.From, d.To, err,
			)
		}

		if result.Completed && isNotCurrentMonth {
			r.repo.MarkCompleted(ctx, d)
		}
	}

	return nil
}
