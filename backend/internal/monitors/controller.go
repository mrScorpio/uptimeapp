package monitors

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrscorpio/uptimeapp/backend/internal/auth"
	"github.com/mrscorpio/uptimeapp/backend/internal/httpjson"
	"github.com/mrscorpio/uptimeapp/backend/internal/store"
	"gorm.io/gorm"
)

type Controller struct {
	DB        *gorm.DB
	Tokens    auth.Tokens
	scheduler *scheduler
}

type createRequest struct {
	URL      string `json:"url"`
	Interval int    `json:"interval_seconds"`
}

const faviconRetryInterval = 6 * time.Hour

func NewController(db *gorm.DB, tokens auth.Tokens) *Controller {
	c := &Controller{DB: db, Tokens: tokens, scheduler: newScheduler(db)}
	c.scheduler.restore(context.Background())
	return c
}

func (c *Controller) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/monitors", c.requireAccess(http.HandlerFunc(c.list)))
	mux.Handle("GET /api/v1/monitors/{id}/checks", c.requireAccess(http.HandlerFunc(c.checks)))
	mux.Handle("POST /api/v1/monitors", c.requireAccess(http.HandlerFunc(c.create)))
	mux.Handle("PATCH /api/v1/monitors/{id}", c.requireAccess(http.HandlerFunc(c.update)))
	mux.Handle("DELETE /api/v1/monitors/{id}", c.requireAccess(http.HandlerFunc(c.delete)))
}

type userIDKey struct{}

func (c *Controller) requireAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := strings.Fields(r.Header.Get("Authorization"))
		if len(header) != 2 || !strings.EqualFold(header[0], "Bearer") {
			httpjson.WriteError(w, http.StatusUnauthorized, "invalid access token")
			return
		}
		id, err := c.Tokens.Verify(header[1])
		if err != nil {
			httpjson.WriteError(w, http.StatusUnauthorized, "invalid access token")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userIDKey{}, id)))
	})
}

// list returns the authenticated user's monitors.
// @Summary List monitors
// @Tags monitors
// @Produce json
// @Security BearerAuth
// @Success 200 {array} store.Monitor
// @Failure 401 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /monitors [get]
func (c *Controller) list(w http.ResponseWriter, r *http.Request) {
	id := r.Context().Value(userIDKey{}).(uint)
	var monitors []store.Monitor
	if err := c.DB.WithContext(r.Context()).Where("user_id = ?", id).Order("created_at DESC").Find(&monitors).Error; err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not load monitors")
		return
	}
	for i := range monitors {
		var latest store.MonitorCheck
		err := c.DB.WithContext(r.Context()).Where("monitor_id = ?", monitors[i].ID).Order("checked_at DESC").First(&latest).Error
		if err == nil {
			monitors[i].LatestCheck = &latest
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not load latest monitor check")
			return
		}
	}
	c.fillMissingFavicons(r.Context(), id, monitors)
	httpjson.WriteJSON(w, http.StatusOK, monitors)
}

// fillMissingFavicons backfills records without a completed favicon lookup.
func (c *Controller) fillMissingFavicons(ctx context.Context, userID uint, monitors []store.Monitor) {
	missing := make([]int, 0)
	for i := range monitors {
		if faviconNeedsRefresh(monitors[i]) {
			missing = append(missing, i)
		}
	}
	if len(missing) == 0 {
		return
	}

	workerCount := 4
	if len(missing) < workerCount {
		workerCount = len(missing)
	}
	jobs := make(chan int)
	var workers sync.WaitGroup
	workers.Add(workerCount)
	for range workerCount {
		go func() {
			defer workers.Done()
			for index := range jobs {
				monitor := &monitors[index]
				data, contentType := fetchFavicon(ctx, monitor.URL)
				fetchedAt := time.Now()
				monitor.FaviconData = data
				monitor.FaviconType = contentType
				monitor.FaviconFetchedAt = &fetchedAt

				updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				c.DB.WithContext(updateCtx).Model(&store.Monitor{}).
					Where("id = ? AND user_id = ?", monitor.ID, userID).
					Updates(map[string]any{"favicon_data": data, "favicon_type": contentType, "favicon_fetched_at": fetchedAt})
				cancel()
			}
		}()
	}

	for _, index := range missing {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
}

func faviconNeedsRefresh(monitor store.Monitor) bool {
	if len(monitor.FaviconData) == 0 || monitor.FaviconFetchedAt == nil {
		return true
	}
	fallback, _ := fallbackFavicon()
	isFallback := monitor.FaviconType == "image/svg+xml" && bytes.Equal(monitor.FaviconData, fallback)
	return isFallback && time.Since(*monitor.FaviconFetchedAt) >= faviconRetryInterval
}

// create adds a monitor for the authenticated user.
// @Summary Create monitor
// @Tags monitors
// @Accept json
// @Produce json
// @Param request body createRequest true "Monitor configuration"
// @Security BearerAuth
// @Success 201 {object} store.Monitor
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /monitors [post]
func (c *Controller) create(w http.ResponseWriter, r *http.Request) {
	var input createRequest
	if err := httpjson.Decode(r, &input); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := validate(&input); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	faviconData, faviconType := fetchFavicon(r.Context(), input.URL)
	fetchedAt := time.Now()
	monitor := store.Monitor{
		UserID:           r.Context().Value(userIDKey{}).(uint),
		URL:              input.URL,
		Interval:         input.Interval,
		FaviconData:      faviconData,
		FaviconType:      faviconType,
		FaviconFetchedAt: &fetchedAt,
	}
	if err := c.DB.WithContext(r.Context()).Create(&monitor).Error; err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not create monitor")
		return
	}
	c.scheduler.start(monitor)
	w.Header().Set("Location", "/api/v1/monitors/"+strconv.FormatUint(uint64(monitor.ID), 10))
	httpjson.WriteJSON(w, http.StatusCreated, monitor)
}

// update changes a monitor owned by the authenticated user.
// @Summary Update monitor
// @Tags monitors
// @Accept json
// @Produce json
// @Param id path int true "Monitor ID"
// @Param request body createRequest true "Updated monitor configuration"
// @Security BearerAuth
// @Success 200 {object} store.Monitor
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /monitors/{id} [patch]
func (c *Controller) update(w http.ResponseWriter, r *http.Request) {
	id, err := monitorID(r)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid monitor ID")
		return
	}
	var input createRequest
	if err := httpjson.Decode(r, &input); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := validate(&input); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	var monitor store.Monitor
	result := c.DB.WithContext(r.Context()).Where("id = ? AND user_id = ?", id, r.Context().Value(userIDKey{}).(uint)).First(&monitor)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			httpjson.WriteError(w, http.StatusNotFound, "monitor not found")
			return
		}
		httpjson.WriteError(w, http.StatusInternalServerError, "could not load monitor")
		return
	}
	urlChanged := monitor.URL != input.URL
	monitor.URL = input.URL
	monitor.Interval = input.Interval
	if urlChanged {
		monitor.FaviconData, monitor.FaviconType = fetchFavicon(r.Context(), input.URL)
		fetchedAt := time.Now()
		monitor.FaviconFetchedAt = &fetchedAt
	}
	if err := c.DB.WithContext(r.Context()).Save(&monitor).Error; err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not update monitor")
		return
	}
	c.scheduler.start(monitor)
	httpjson.WriteJSON(w, http.StatusOK, monitor)
}

// delete soft-deletes a monitor owned by the authenticated user.
// @Summary Delete monitor
// @Tags monitors
// @Produce json
// @Param id path int true "Monitor ID"
// @Security BearerAuth
// @Success 204 "No Content"
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /monitors/{id} [delete]
func (c *Controller) delete(w http.ResponseWriter, r *http.Request) {
	id, err := monitorID(r)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid monitor ID")
		return
	}
	result := c.DB.WithContext(r.Context()).Where("id = ? AND user_id = ?", id, r.Context().Value(userIDKey{}).(uint)).Delete(&store.Monitor{})
	if result.Error != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not delete monitor")
		return
	}
	if result.RowsAffected == 0 {
		httpjson.WriteError(w, http.StatusNotFound, "monitor not found")
		return
	}
	c.scheduler.stop(id)
	if err := c.DB.WithContext(r.Context()).Where("monitor_id = ?", id).Delete(&store.MonitorCheck{}).Error; err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not delete monitor checks")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checks returns the authenticated user's checks from the last 24 hours.
// @Summary List monitor checks
// @Tags monitors
// @Produce json
// @Param id path int true "Monitor ID"
// @Security BearerAuth
// @Success 200 {array} store.MonitorCheck
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /monitors/{id}/checks [get]
func (c *Controller) checks(w http.ResponseWriter, r *http.Request) {
	id, err := monitorID(r)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid monitor ID")
		return
	}
	userID := r.Context().Value(userIDKey{}).(uint)
	var monitor store.Monitor
	if result := c.DB.WithContext(r.Context()).Where("id = ? AND user_id = ?", id, userID).First(&monitor); errors.Is(result.Error, gorm.ErrRecordNotFound) {
		httpjson.WriteError(w, http.StatusNotFound, "monitor not found")
		return
	} else if result.Error != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not load monitor")
		return
	}
	checks := []store.MonitorCheck{}
	if err := c.DB.WithContext(r.Context()).Where("monitor_id = ? AND checked_at >= ?", id, time.Now().UTC().Add(-24*time.Hour)).Order("checked_at ASC").Find(&checks).Error; err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not load monitor checks")
		return
	}
	httpjson.WriteJSON(w, http.StatusOK, checks)
}

func monitorID(r *http.Request) (uint, error) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		return 0, strconv.ErrSyntax
	}
	return uint(id), nil
}

func validate(input *createRequest) error {
	input.URL = strings.TrimSpace(input.URL)
	parsed, err := url.ParseRequestURI(input.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.ContainsAny(input.URL, "\r\n") {
		return errors.New("URL must be a valid HTTP or HTTPS address")
	}
	if input.Interval < 10 || input.Interval > 86400 {
		return errors.New("interval_seconds must be between 10 and 86400")
	}
	return nil
}
