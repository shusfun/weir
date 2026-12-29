package center

import (
	"context"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

const onboardingKey = "onboarding-progress"

var onboardingSteps = []string{"brand", "notify", "gate", "node", "routing", "user_link", "import_verify"}

type onboardingProgress struct {
	Dismissed bool     `json:"dismissed"`
	Completed []string `json:"completed"`
	UpdatedAt string   `json:"updated_at"`
}

func completedOnboardingSteps(input []string) []string {
	out := make([]string, 0, len(onboardingSteps))
	for _, step := range onboardingSteps {
		if slices.Contains(input, step) {
			out = append(out, step)
		}
	}
	return out
}

func (s *Server) onboardingRoutes(admin *gin.RouterGroup) {
	admin.GET("/onboarding", s.getOnboarding)
	admin.PUT("/onboarding", s.putOnboarding)
}

func (s *Server) readOnboarding(ctx context.Context) (onboardingProgress, error) {
	progress := onboardingProgress{Completed: []string{}}
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(onboardingKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return progress, nil
	}
	if err != nil {
		return progress, err
	}
	err = decodeStrict(row.Value, &progress)
	progress.Completed = completedOnboardingSteps(progress.Completed)
	return progress, err
}

func (s *Server) getOnboarding(c *gin.Context) {
	progress, err := s.readOnboarding(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "onboarding_unavailable", err)
		return
	}
	c.JSON(200, progress)
}

func (s *Server) putOnboarding(c *gin.Context) {
	var req struct {
		Dismissed *bool     `json:"dismissed"`
		Completed *[]string `json:"completed"`
		UpdatedAt string    `json:"updated_at"`
	}
	if !bind(c, &req) {
		return
	}
	if req.Dismissed == nil && req.Completed == nil {
		failure(c, 422, "invalid_onboarding_progress")
		return
	}
	ctx := c.Request.Context()
	var progress onboardingProgress
	err := s.Store.Lock.Do(ctx, onboardingKey, func(ctx context.Context) error {
		value, err := s.readOnboarding(ctx)
		if err != nil {
			return err
		}
		if req.Dismissed != nil {
			value.Dismissed = *req.Dismissed
		}
		if req.Completed != nil {
			value.Completed = completedOnboardingSteps(*req.Completed)
		}
		value.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		progress = value
		valData, encErr := toMap(value)
		if encErr != nil {
			return encErr
		}
		return s.Store.Ent.Setting.Create().SetKey(onboardingKey).SetValue(valData).
			OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
	})
	if err != nil {
		failInternal(c, 503, "onboarding_unavailable", err)
		return
	}
	c.JSON(200, progress)
}
