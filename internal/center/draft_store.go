package center

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
)

func (s *Server) saveDraft(ctx context.Context, d *Draft) error {
	if d == nil {
		return errInvalidDraftOrigin
	}
	if _, err := draftPolicy(d.Origin); err != nil {
		return err
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := s.Store.KV.Set(ctx, draftPrefix+d.ID, string(b), draftTTL); err != nil {
		return err
	}
	s.notifyConsole("drafts", "")
	return nil
}

var errDraftNotFound = errors.New("draft_not_found")

func (s *Server) loadDraft(ctx context.Context, id string) (*Draft, error) {
	if id == "" || len(id) > 64 {
		return nil, errDraftNotFound
	}
	raw, ok, err := s.Store.KV.Get(ctx, draftPrefix+id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errDraftNotFound
	}
	var d Draft
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, err
	}
	if _, err := draftPolicy(d.Origin); err != nil {
		return nil, err
	}
	return &d, nil
}

// pendingDrafts 返回等待确认的草稿（旧到新）与读取失败的条目数，控制台据此依次弹出确认窗。
func (s *Server) pendingDrafts(ctx context.Context) ([]*Draft, int, error) {
	keys, err := s.Store.KV.Keys(ctx, draftPrefix, 500)
	if err != nil {
		s.tasks.note("draft-read", err)
		return nil, 0, err
	}
	var out []*Draft
	unreadable := 0
	for _, k := range keys {
		id := strings.TrimPrefix(k, draftPrefix)
		d, err := s.loadDraft(ctx, id)
		if err != nil {
			if !errors.Is(err, errDraftNotFound) {
				unreadable++
				slog.WarnContext(ctx, "read pending draft failed", "draft_id", id, "err", sanitizeReasonError(err))
				s.tasks.note("draft-read", err)
			}
			continue
		}
		if d.Status != "passed" {
			continue
		}
		// 正在执行的草稿不再弹确认窗；读取状态失败时保守跳过并上报异常。
		_, applying, err := s.Store.KV.Get(ctx, draftApplying+d.ID)
		if err != nil {
			unreadable++
			slog.WarnContext(ctx, "read pending draft applying flag failed", "draft_id", d.ID, "err", sanitizeReasonError(err))
			s.tasks.note("draft-read", err)
			continue
		}
		if !applying {
			out = append(out, d)
		}
	}
	if unreadable == 0 {
		s.tasks.note("draft-read", nil)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if len(out) > maxDraftsLimit {
		out = out[:maxDraftsLimit]
	}
	return out, unreadable, nil
}
