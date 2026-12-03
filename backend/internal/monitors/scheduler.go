package monitors

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/mrscorpio/uptimeapp/backend/internal/store"
	"gorm.io/gorm"
)

type scheduler struct {
	db     *gorm.DB
	client *http.Client
	mu     sync.Mutex
	jobs   map[uint]context.CancelFunc
}

func newScheduler(db *gorm.DB) *scheduler {
	return &scheduler{db: db, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, jobs: make(map[uint]context.CancelFunc)}
}

func checkURL(ctx context.Context, client *http.Client, siteURL string) int {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, siteURL, nil)
	if err != nil {
		return 0
	}
	response, err := client.Do(request)
	if err != nil {
		return 0
	}
	defer response.Body.Close()
	return response.StatusCode
}

func (s *scheduler) restore(ctx context.Context) {
	var monitors []store.Monitor
	if err := s.db.WithContext(ctx).Find(&monitors).Error; err != nil {
		return
	}
	for _, monitor := range monitors {
		s.start(monitor)
	}
}

func (s *scheduler) start(monitor store.Monitor) {
	s.mu.Lock()
	if cancel := s.jobs[monitor.ID]; cancel != nil {
		cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.jobs[monitor.ID] = cancel
	s.mu.Unlock()
	go func() {
		check := func() {
			code := checkURL(ctx, s.client, monitor.URL)
			if ctx.Err() != nil {
				return
			}
			result := store.MonitorCheck{MonitorID: monitor.ID, CheckedAt: time.Now().UTC(), StatusCode: code, Available: code == http.StatusOK}
			writeCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			s.db.WithContext(writeCtx).Create(&result)
		}
		check()
		ticker := time.NewTicker(time.Duration(monitor.Interval) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check()
			}
		}
	}()
}

func (s *scheduler) stop(id uint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.jobs[id]; cancel != nil {
		cancel()
		delete(s.jobs, id)
	}
}
