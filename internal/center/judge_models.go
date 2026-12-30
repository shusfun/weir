package center

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sort"
	"time"
)

const (
	judgeModelsTimeout      = 15 * time.Second
	judgeModelsMaxPages     = 5
	judgeModelsMaxPageBytes = 2 << 20
	judgeModelsMaxCount     = 2000
)

func classifyJudgeModelsErr(ctx context.Context, err error) (int, string) {
	code := classifyJudgeContextOrNetErr(ctx, err)
	if code == "inference_timeout" {
		return http.StatusGatewayTimeout, "judge_models_timeout"
	}
	return http.StatusBadGateway, code
}

func fetchJudgeModels(ctx context.Context, client *http.Client, protocol, baseURL, apiKey string) (judgeModelsResponse, int, string, error) {
	adapter, err := judgeAdapterFor(protocol)
	if err != nil {
		return judgeModelsResponse{}, http.StatusBadRequest, "invalid_judge_protocol", err
	}
	norm, urlErr := validateJudgeBaseURL(baseURL)
	if urlErr != nil {
		return judgeModelsResponse{}, http.StatusBadRequest, judgeBaseURLErrorCode(urlErr), urlErr
	}
	if client == nil {
		client = newJudgeHTTPClient()
	}
	callCtx, cancel := context.WithTimeout(ctx, judgeModelsTimeout)
	defer cancel()

	query := adapter.initialModelsQuery()
	seenQueries := make(map[string]struct{}, judgeModelsMaxPages)
	seen := make(map[string]judgeModelItem)
	truncated := false

	for page := 0; page < judgeModelsMaxPages; page++ {
		if callCtx.Err() != nil {
			status, code := classifyJudgeModelsErr(callCtx, callCtx.Err())
			return judgeModelsResponse{}, status, code, callCtx.Err()
		}
		endpoint := norm + "/models"
		if len(query) > 0 {
			endpoint += "?" + query.Encode()
		}
		if _, dup := seenQueries[endpoint]; dup {
			return judgeModelsResponse{}, http.StatusBadGateway, "judge_models_invalid_response", errors.New("repeated pagination cursor")
		}
		seenQueries[endpoint] = struct{}{}

		req, reqErr := http.NewRequestWithContext(callCtx, http.MethodGet, endpoint, nil)
		if reqErr != nil {
			return judgeModelsResponse{}, http.StatusBadGateway, "judge_unreachable", reqErr
		}
		adapter.setAuthHeaders(req.Header, apiKey)

		resp, doErr := client.Do(req)
		if doErr != nil {
			status, code := classifyJudgeModelsErr(callCtx, doErr)
			return judgeModelsResponse{}, status, code, doErr
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, judgeModelsMaxPageBytes+1))
		_ = resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return judgeModelsResponse{}, http.StatusBadGateway, classifyJudgeHTTPStatus(resp.StatusCode), errors.New("judge models HTTP error")
		}
		if readErr != nil {
			status, code := classifyJudgeModelsErr(callCtx, readErr)
			return judgeModelsResponse{}, status, code, readErr
		}
		if len(raw) > judgeModelsMaxPageBytes {
			return judgeModelsResponse{}, http.StatusBadGateway, "judge_models_invalid_response", errors.New("judge models response exceeds 2MiB limit")
		}

		items, nextQuery, hasMore, parseErr := adapter.parseModelsPage(raw)
		if parseErr != nil {
			return judgeModelsResponse{}, http.StatusBadGateway, "judge_models_invalid_response", parseErr
		}
		for _, item := range items {
			if existing, exists := seen[item.ID]; exists {
				if existing.Name == "" && item.Name != "" {
					existing.Name = item.Name
					seen[item.ID] = existing
				}
				continue
			}
			if len(seen) >= judgeModelsMaxCount {
				truncated = true
				break
			}
			seen[item.ID] = item
		}
		if truncated {
			break
		}
		if !hasMore {
			break
		}
		if page == judgeModelsMaxPages-1 {
			truncated = true
			break
		}
		query = nextQuery
	}

	models := make([]judgeModelItem, 0, len(seen))
	for _, item := range seen {
		models = append(models, item)
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	return judgeModelsResponse{
		Models:    models,
		Truncated: truncated,
	}, http.StatusOK, "", nil
}
