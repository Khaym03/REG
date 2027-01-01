package repo

import (
	"context"
	"testing"
	"time"

	"github.com/Khaym03/REG/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memPersistence struct {
	data RepositoryData
}

func (m *memPersistence) Load() (RepositoryData, error) {
	return m.data, nil
}

func (m *memPersistence) Save(d RepositoryData) error {
	m.data = d
	return nil
}

func TestJSONReceptionRepositoryIsCompleted(t *testing.T) {
	decRange := domain.DateRange{
		From: time.Date(2026, time.December, 1, 0, 0, 0, 0, time.Local),
		To:   time.Date(2026, time.December, 31, 0, 0, 0, 0, time.Local),
	}

	tests := []struct {
		name     string
		state    domain.ReceptionResult
		expected bool
	}{
		{
			name: "legacy completed without completed_at is treated as not completed",
			state: domain.ReceptionResult{
				Processed: 5,
				Completed: true,
			},
			expected: false,
		},
		{
			name: "completed before end of month is treated as not completed",
			state: domain.ReceptionResult{
				Processed:   5,
				Completed:   true,
				CompletedAt: time.Date(2026, time.December, 20, 12, 0, 0, 0, time.Local),
			},
			expected: false,
		},
		{
			name: "completed at exact end of month is completed",
			state: domain.ReceptionResult{
				Processed:   5,
				Completed:   true,
				CompletedAt: time.Date(2027, time.January, 1, 0, 0, 0, 0, time.Local),
			},
			expected: true,
		},
		{
			name: "completed after end of month is completed",
			state: domain.ReceptionResult{
				Processed:   5,
				Completed:   true,
				CompletedAt: time.Date(2027, time.January, 2, 9, 30, 0, 0, time.Local),
			},
			expected: true,
		},
		{
			name: "not completed even with timestamp is false",
			state: domain.ReceptionResult{
				Processed:   2,
				Completed:   false,
				CompletedAt: time.Date(2027, time.January, 2, 9, 30, 0, 0, time.Local),
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := NewJSONStore[RepositoryData](&memPersistence{
				data: RepositoryData{
					Months:         map[string][]domain.Guide{},
					Rubros:         map[string]domain.Rubro{},
					ReceptionState: map[string]domain.ReceptionResult{decRange.MonthKey(): tt.state},
				},
			})
			r := NewJSONReceptionRepository(store)

			completed, err := r.IsCompleted(context.Background(), decRange)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, completed)
		})
	}
}
