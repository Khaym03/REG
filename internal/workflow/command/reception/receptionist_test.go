package reception

import (
	"context"
	"testing"
	"time"

	"github.com/Khaym03/REG/internal/domain"
	"github.com/Khaym03/REG/internal/event"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubReceptionRepo struct {
	completed    map[string]bool
	saved        []domain.DateRange
	savedResults []domain.ReceptionResult
	marked       []domain.DateRange
}

func (s *stubReceptionRepo) IsCompleted(_ context.Context, d domain.DateRange) (bool, error) {
	return s.completed[d.From.Format("2006-01")], nil
}

func (s *stubReceptionRepo) SaveProgress(_ context.Context, d domain.DateRange, r domain.ReceptionResult) error {
	s.saved = append(s.saved, d)
	s.savedResults = append(s.savedResults, r)
	return nil
}

func (s *stubReceptionRepo) GetProgress(_ context.Context, _ domain.DateRange) (domain.ReceptionResult, error) {
	return domain.ReceptionResult{}, nil
}

func (s *stubReceptionRepo) MarkCompleted(_ context.Context, d domain.DateRange) error {
	s.marked = append(s.marked, d)
	return nil
}

type stubReceptionService struct {
	received []ReceptionOptions
	result   func(ReceptionOptions) ReceptionResult
}

func (s *stubReceptionService) Receive(_ context.Context, _ Session, opt ReceptionOptions) (ReceptionResult, error) {
	s.received = append(s.received, opt)
	if s.result != nil {
		return s.result(opt), nil
	}
	return ReceptionResult{Processed: 1, Completed: true}, nil
}

func TestReceptionistHandlerPassesMonthlyDateRange(t *testing.T) {
	repo := &stubReceptionRepo{
		completed: map[string]bool{
			"2026-02": true,
		},
	}
	svc := &stubReceptionService{}
	handler := NewReceptionistHandler(
		repo,
		svc,
		logrus.NewEntry(logrus.StandardLogger()),
		event.NewFakeBus(),
	)

	from := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.Local)
	to := time.Date(2026, time.March, 20, 0, 0, 0, 0, time.Local)

	err := handler.Handle(context.Background(), nil, ReceptionistCommand{
		Date: domain.DateRange{
			From: from,
			To:   to,
		},
		ReceiveGuidesInTransit: true,
	})
	require.NoError(t, err)

	// Feb is already completed and not the current month, so Jan and Mar should be processed.
	require.Len(t, svc.received, 2)

	// Each call must receive its single-month DateRange (d), not the full multi-month cmd.Date.
	assert.Equal(t, time.Date(2026, time.January, 1, 0, 0, 0, 0, time.Local), svc.received[0].Date.From)
	assert.Equal(t, time.Date(2026, time.January, 31, 0, 0, 0, 0, time.Local), svc.received[0].Date.To)
	assert.True(t, svc.received[0].ReceiveGuidesInTransit)

	assert.Equal(t, time.Date(2026, time.March, 1, 0, 0, 0, 0, time.Local), svc.received[1].Date.From)
	assert.Equal(t, time.Date(2026, time.March, 31, 0, 0, 0, 0, time.Local), svc.received[1].Date.To)
	assert.True(t, svc.received[1].ReceiveGuidesInTransit)
}

func TestReceptionistHandlerCompletionRules(t *testing.T) {
	now := time.Now()
	prevMonthStart := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.Local)
	prevPrevMonthStart := time.Date(now.Year(), now.Month()-2, 1, 0, 0, 0, 0, time.Local)
	currentMonthKey := now.Format("2006-01")
	prevMonthKey := prevMonthStart.Format("2006-01")
	prevPrevMonthKey := prevPrevMonthStart.Format("2006-01")

	repo := &stubReceptionRepo{completed: map[string]bool{}}
	svc := &stubReceptionService{
		result: func(opt ReceptionOptions) ReceptionResult {
			// prevPrevMonth has remaining skipped (in-transit) rows -> Completed is false
			if opt.Date.MonthKey() == prevPrevMonthKey {
				return ReceptionResult{Processed: 0, Completed: false}
			}
			// prevMonth and currentMonth report Completed: true from scraper
			return ReceptionResult{Processed: 1, Completed: true}
		},
	}

	handler := NewReceptionistHandler(
		repo,
		svc,
		logrus.NewEntry(logrus.StandardLogger()),
		event.NewFakeBus(),
	)

	err := handler.Handle(context.Background(), nil, ReceptionistCommand{
		Date: domain.DateRange{
			From: prevPrevMonthStart,
			To:   now,
		},
	})
	require.NoError(t, err)

	// Only prevMonth (past month with Completed == true) should be marked completed.
	require.Len(t, repo.marked, 1)
	assert.Equal(t, prevMonthKey, repo.marked[0].MonthKey())

	// Check saved progress flags per month.
	savedByMonth := make(map[string]domain.ReceptionResult, len(repo.saved))
	for i, d := range repo.saved {
		savedByMonth[d.MonthKey()] = repo.savedResults[i]
	}

	assert.False(t, savedByMonth[prevPrevMonthKey].Completed, "past month with skipped rows must not be completed")
	assert.True(t, savedByMonth[prevMonthKey].Completed, "past month with no rows remaining should be completed")
	assert.False(t, savedByMonth[currentMonthKey].Completed, "current month must never be saved as completed")
}
