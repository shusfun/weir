package gate

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/publicnet"
)

type workerObservations struct {
	sync.RWMutex
	sources   map[string]bool
	sourcesAt time.Time
}

// Probes run outside the downlink loop so a slow runtime cannot block config
// synchronization. Their results contain no upstream body, endpoint or token.
func (a *Agent) observeWorkerSources(ctx context.Context) {
	var sourcesAt time.Time
	for ctx.Err() == nil {
		if time.Since(sourcesAt) >= 5*time.Minute {
			sources := probeWorkerSources(ctx, a.workerHTTP(publicnet.Client(3*time.Second)))
			a.workerObserved.Lock()
			a.workerObserved.sources = sources
			a.workerObserved.sourcesAt = time.Now().UTC()
			a.workerObserved.Unlock()
			sourcesAt = time.Now()
		}
		sleep(ctx, time.Minute)
	}
}

func (a *Agent) workerCapabilities() contracts.CapabilityDocument {
	caps := workerCapabilities()
	a.workerObserved.RLock()
	caps.Sources = make(map[string]bool, len(a.workerObserved.sources))
	for name, reachable := range a.workerObserved.sources {
		caps.Sources[name] = reachable
	}
	a.workerObserved.RUnlock()
	return caps
}

func probeWorkerSources(ctx context.Context, client *http.Client) map[string]bool {
	defer client.CloseIdleConnections()
	endpoints := []struct{ name, url string }{
		{"github", "https://api.github.com/"},
		{"huggingface", "https://huggingface.co/"},
		{"hf_mirror", "https://hf-mirror.com/"},
		{"modelscope", "https://modelscope.cn/"},
	}
	out := map[string]bool{}
	for _, endpoint := range endpoints {
		if ctx.Err() != nil {
			break
		}
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, endpoint.url, nil)
		if err == nil {
			var response *http.Response
			response, err = client.Do(req)
			if err == nil {
				out[endpoint.name] = response.StatusCode >= 200 && response.StatusCode < 400
				response.Body.Close()
			}
		}
		if err != nil && ctx.Err() == nil {
			out[endpoint.name] = false
		}
		cancel()
	}
	return out
}
