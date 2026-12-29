package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	dailyBriefKVPrefix = "daily-brief:"
	dailyBriefKVTTL    = 48 * time.Hour
	dailyBriefMaxPools = 3
)

// DailyBrief 在每日设定时刻（按中心本地时区）发送一次 Telegram 纯文本简报。
// 未开启、未配置 Telegram 或未到点时直接返回，不读写任何 KV；送信失败时删占位键以便下一轮重试。
func (s *Server) DailyBrief(ctx context.Context, now time.Time) (err error) {
	sent := false
	finish := operationStage(ctx, "notify.daily_brief",
		"sent", stageValue(func() slog.Value { return slog.BoolValue(sent) }),
	)
	defer func() { finish(err) }()

	if now.IsZero() {
		now = time.Now()
	}
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		return err
	}
	if !cfg.DailyBrief.Enabled {
		return nil
	}
	if !cfg.Enabled || cfg.BotToken == "" || cfg.ChatID == "" {
		return nil
	}
	hour, minute, ok := parseDailyBriefTime(cfg.DailyBrief.Time)
	if !ok {
		return fmt.Errorf("invalid_daily_brief_time: %q", cfg.DailyBrief.Time)
	}
	localNow := now.In(time.Local)
	scheduled := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, localNow.Location())
	if localNow.Before(scheduled) {
		return nil
	}

	kvKey := dailyBriefKVPrefix + localNow.Format("2006-01-02")
	acquired, err := s.Store.KV.SetNX(ctx, kvKey, "sending", dailyBriefKVTTL)
	if err != nil {
		return fmt.Errorf("占位每日简报发送状态失败: %w", err)
	}
	if !acquired {
		return nil
	}

	text := s.buildDailyBrief(ctx, now.UTC(), localNow, cfg)
	if sendErr := s.Notify(ctx, text); sendErr != nil {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if delErr := s.Store.KV.Del(cleanCtx, kvKey); delErr != nil {
			return errors.Join(sendErr, fmt.Errorf("清理每日简报占位失败: %w", delErr))
		}
		return sendErr
	}
	if setErr := s.Store.KV.Set(ctx, kvKey, "sent", dailyBriefKVTTL); setErr != nil {
		return fmt.Errorf("标记每日简报已发送失败: %w", setErr)
	}
	sent = true
	return nil
}

func (s *Server) buildDailyBrief(ctx context.Context, nowUTC, localNow time.Time, cfg NotifySettings) string {
	lines := []string{
		fmt.Sprintf("%s 每日简报 %s", s.brandName(ctx), localNow.Format("01-02")),
	}

	// 1. 订阅
	if subConds, err := s.subAlertConditions(ctx, nowUTC, cfg); err != nil {
		lines = append(lines, "订阅：未知")
	} else {
		gapCount := 0
		for _, a := range subConds {
			if a.Kind == alertSubPullGap && a.Severity != "" {
				gapCount++
			}
		}
		lines = append(lines, fmt.Sprintf("订阅：当前推测断档链接 %d 条", gapCount))
	}

	// 先读自优化设置（既用于线路下限，也用于模式文案）；失败时低冗余池计数与自优化模式均显示未知。
	autoOptCfg, autoOptErr := s.autoOptimizeSettings(ctx)
	minGates := defaultAutoOptimizeMinIndependentGates
	if autoOptErr == nil {
		minGates = effectiveMinIndependentGates(autoOptCfg.MinIndependentGates)
	}

	// 2. 线路
	if counts, err := s.poolGroupCounts(ctx, nowUTC, minGates); err != nil {
		lines = append(lines, "线路：未知")
	} else {
		singleCount, lowCount := 0, 0
		var singleNames []string
		for _, c := range counts {
			if c.SinglePoint {
				singleCount++
				if len(singleNames) < dailyBriefMaxPools {
					singleNames = append(singleNames, c.Name)
				}
			}
			if autoOptErr == nil && c.LowRedundancy {
				lowCount++
			}
		}
		lowText := fmt.Sprintf("%d 个", lowCount)
		if autoOptErr != nil {
			lowText = "未知"
		}
		if singleCount > 0 {
			nameList := strings.Join(singleNames, "、")
			if singleCount > dailyBriefMaxPools {
				nameList += " 等"
			}
			lines = append(lines, fmt.Sprintf("线路：单点池 %d 个（%s），低冗余池 %s", singleCount, nameList, lowText))
		} else {
			lines = append(lines, fmt.Sprintf("线路：单点池 0 个，低冗余池 %s", lowText))
		}
	}

	// 3. 自优化
	runs, runsErr := s.listAutoOptimizeRuns(ctx, autoOptimizeMaxRuns)
	circuit, circuitErr := s.autoOptimizeCircuit(ctx)
	if runsErr != nil && autoOptErr != nil {
		lines = append(lines, "自优化：未知")
	} else {
		statsPart := "未知"
		if runsErr == nil {
			c := summarizeAutoOptimizeRuns24h(runs, nowUTC)
			statsPart = fmt.Sprintf("近 24 小时影子 %d 次 / 执行 %d 次 / 回退 %d 次 / 拦下 %d 次 / 撤销失败 %d 次",
				c.Shadow, c.Applied, c.RolledBack+c.RollbackFailed, c.Blocked, c.RevokeFailed)
			if c.Revoking > 0 {
				statsPart += fmt.Sprintf(" / 撤销中 %d 次", c.Revoking)
			}
			if c.Revoked > 0 {
				statsPart += fmt.Sprintf(" / 已撤销 %d 次", c.Revoked)
			}
			if c.Unknown > 0 {
				statsPart += fmt.Sprintf(" / 未知 %d 次", c.Unknown)
			}
		}
		modeLabel := "未知"
		if autoOptErr == nil {
			modeLabel = autoOptimizeModeLabel(autoOptCfg.Mode)
		}
		lines = append(lines, fmt.Sprintf("自优化：%s，当前模式：%s", statsPart, modeLabel))
	}
	if circuitErr != nil {
		lines = append(lines, "自优化熔断：未知")
	} else if circuit.Open {
		lines = append(lines, fmt.Sprintf("熔断中：%s", firstNonEmpty(circuit.Reason, "熔断器已打开")))
	}

	// 4. 待处理草稿
	if drafts, unreadable, err := s.briefPendingDraftsFn()(ctx); err != nil {
		lines = append(lines, "待处理草稿：未知")
	} else if unreadable > 0 {
		lines = append(lines, fmt.Sprintf("待处理草稿：%d 份（另 %d 份读取失败）", len(drafts), unreadable))
	} else {
		lines = append(lines, fmt.Sprintf("待处理草稿：%d 份", len(drafts)))
	}

	return strings.Join(lines, "\n")
}

func autoOptimizeModeLabel(mode string) string {
	switch mode {
	case autoOptimizeModeOff:
		return "关闭"
	case autoOptimizeModeShadow:
		return "影子"
	case autoOptimizeModeAuto:
		return "自动"
	default:
		return "未知"
	}
}
