package scraper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Eurekaimer/yuri_scraper/internal/search"
	"github.com/Eurekaimer/yuri_scraper/internal/transport"
)

type chapterJob struct {
	index   int
	chapter search.Chapter
}
type chapterResult struct {
	index  int
	path   string
	cached bool
	err    error
	retry  bool
}

// Only the coordinator publishes; dropping an old intermediate event leaves a
// bounded mailbox with the most recent counts, including the final result.
func publishProgress(progress chan Progress, event Progress) {
	select {
	case progress <- event:
		return
	default:
	}
	select {
	case <-progress:
	default:
	}
	progress <- event
}

func (e *Engine) run(ctx context.Context, adapter search.SiteAdapter, meta search.SearchResult, chapters []search.Chapter, cacheDir string, workerCount int, progress chan Progress) {
	defer func() { e.running.Store(false); close(progress) }()
	state := Progress{ChapterIndex: -1, TotalChapters: len(chapters), Phase: "downloading"}
	publishProgress(progress, state)
	jobs := make(chan chapterJob, workerCount)
	results := make(chan chapterResult, workerCount)
	var workers sync.WaitGroup
	for range workerCount {
		workers.Add(1)
		go e.work(ctx, adapter, cacheDir, jobs, results, &workers)
	}
	paths := make([]string, len(chapters))
	failures := make(map[int]error)
	// Dispatch directly from the original plan. Subsequent rounds retain
	// only the indices of the still-missing, retryable chapters.
	var pending []int
rounds:
	for round := 0; ; round++ {
		count := len(chapters)
		if round > 0 {
			count = len(pending)
		}
		var next []int
		var serverDelay time.Duration
		for sent, received := 0, 0; received < count; {
			var send chan<- chapterJob
			var job chapterJob
			if sent < count {
				index := sent
				if round > 0 {
					index = pending[sent]
				}
				send, job = jobs, chapterJob{index: index, chapter: chapters[index]}
			}
			var result chapterResult
			select {
			case <-ctx.Done():
				break rounds
			case send <- job:
				sent++
				continue
			case result = <-results:
				received++
			}
			// A source can lower its ceiling mid-book after human verification.
			if policy, ok := adapter.(search.ScrapePolicyProvider); ok {
				e.tightenPolicy(policy)
			}
			chapter := chapters[result.index]
			event := state
			event.ChapterIndex, event.ChapterTitle, event.ChapterURL = result.index, chapter.Title, chapter.URL
			event.Error, event.Done, event.Cached = result.err, result.err == nil, result.cached
			_, wasFailed := failures[result.index]
			if result.err != nil {
				failures[result.index] = result.err
				if !wasFailed {
					state.Failed++
				}
				if result.retry && round < e.cfg.RetryCount {
					next = append(next, result.index)
					serverDelay = max(serverDelay, transport.RetryAfter(result.err))
				}
			} else {
				if wasFailed {
					delete(failures, result.index)
					state.Failed--
				}
				paths[result.index] = result.path
				state.Completed++
				if result.cached {
					state.CachedCount++
				}
			}
			event.Completed, event.Failed, event.CachedCount = state.Completed, state.Failed, state.CachedCount
			publishProgress(progress, event)
		}
		if ctx.Err() != nil || len(next) == 0 {
			break
		}
		e.mu.Lock()
		e.requestedWorkers = max(int64(1), e.concurrency/2)
		current := min(e.requestedRate, e.maxRate)
		e.requestedRate = min(current, max(SpeedSlow.rateLimit(), current/2))
		e.applyPolicyLocked()
		e.mu.Unlock()
		state.Phase = "backfilling"
		publishProgress(progress, state)
		if waitContext(ctx, max(retryDelay(e.cfg.RetryDelay, round+1), serverDelay)) != nil {
			break
		}
		pending = next
	}
	close(jobs)
	workers.Wait()
	if err := ctx.Err(); err != nil {
		state.Phase, state.Error = "canceled", err
		publishProgress(progress, state)
		return
	}
	failed := make([]FailedChapter, 0, len(failures))
	for index, err := range failures {
		chapter := chapters[index]
		failed = append(failed, FailedChapter{Index: index, Title: chapter.Title, URL: chapter.URL, Error: err.Error()})
	}
	sort.Slice(failed, func(i, j int) bool { return failed[i].Index < failed[j].Index })
	manifestPath := filepath.Join(e.cfg.OutputDir, bookOutputStem(meta)+".failed.json")
	if len(failed) > 0 {
		var err error
		state.FailedFile, err = saveFailedChapters(manifestPath, failed)
		if err != nil {
			state.Phase, state.Error = "failed", fmt.Errorf("save failed chapters: %w", err)
			publishProgress(progress, state)
			return
		}
	}
	if state.Completed == 0 {
		state.Phase, state.Error = "failed", fmt.Errorf("all %d chapter pages failed; first failure (%s): %w", len(chapters), failed[0].Title, failures[failed[0].Index])
		publishProgress(progress, state)
		return
	}
	state.Phase = "exporting"
	publishProgress(progress, state)
	outputFile, err := e.writeOutput(ctx, adapter, meta, chapters, paths, failed)
	if err != nil {
		state.Phase = "failed"
		if ctx.Err() != nil {
			state.Phase = "canceled"
		}
		state.Error = fmt.Errorf("write output: %w", err)
		publishProgress(progress, state)
		return
	}
	state.OutputFile, state.Phase = outputFile, "completed"
	if len(failed) > 0 {
		state.Phase = "partial"
		if auth, ok := adapter.(search.CredentialsAuthenticator); ok && !auth.IsAuthenticated() {
			state.Error = fmt.Errorf("%s 登录或验证未完成，请重新登录后从书库回填失败章节", adapter.Name())
			for _, item := range failed {
				var guided interface{ Guidance() string }
				if errors.As(failures[item.Index], &guided) {
					state.Error = fmt.Errorf("%w：%v。%s", state.Error, failures[item.Index], guided.Guidance())
					break
				}
			}
		}
	} else {
		if err := os.RemoveAll(cacheDir); err != nil {
			state.Phase, state.Error = "failed", fmt.Errorf("remove completed checkpoint cache: %w", err)
		}
		if err := os.Remove(manifestPath); err != nil && !os.IsNotExist(err) {
			state.Phase, state.Error = "failed", fmt.Errorf("remove obsolete failure manifest: %w", err)
		}
	}
	publishProgress(progress, state)
}

// work pulls chapter jobs until the queue closes. Each in-flight request holds
// one admission slot, so a raised budget admits the extra workers immediately.
func (e *Engine) work(ctx context.Context, adapter search.SiteAdapter, cacheDir string, jobs <-chan chapterJob, results chan<- chapterResult, workers *sync.WaitGroup) {
	defer workers.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-jobs:
			if !ok {
				return
			}
			if err := e.acquireWorker(ctx); err != nil {
				return
			}
			result := e.fetchChapter(ctx, adapter, cacheDir, job)
			e.releaseWorker()
			select {
			case results <- result:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (e *Engine) fetchChapter(ctx context.Context, adapter search.SiteAdapter, cacheDir string, job chapterJob) chapterResult {
	if err := ctx.Err(); err != nil {
		return chapterResult{index: job.index, err: err}
	}
	path := filepath.Join(cacheDir, shortHash(job.chapter.URL)+".txt")
	if cached, err := validCheckpoint(path); err != nil {
		return chapterResult{index: job.index, err: err}
	} else if cached {
		return chapterResult{index: job.index, path: path, cached: true}
	}
	if auth, ok := adapter.(search.CredentialsAuthenticator); ok && auth.RequiresAuthentication() && !auth.IsAuthenticated() {
		return chapterResult{index: job.index, err: &transport.PermanentError{Err: fmt.Errorf("source authentication is required")}}
	}
	if err := e.limiter.Wait(ctx); err != nil {
		return chapterResult{index: job.index, err: err}
	}
	content, err := adapter.GetChapterContent(ctx, job.chapter.URL)
	if err := ctx.Err(); err != nil {
		return chapterResult{index: job.index, err: err}
	}
	if err != nil {
		return chapterResult{index: job.index, err: err, retry: transport.CanRetry(err)}
	}
	if strings.TrimSpace(content) == "" {
		return chapterResult{index: job.index, err: &transport.PermanentError{Err: fmt.Errorf("empty chapter content")}}
	}
	if err := writeChapterCheckpoint(cacheDir, job.chapter.URL, content); err != nil {
		return chapterResult{index: job.index, err: err}
	}
	return chapterResult{index: job.index, path: path}
}

func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryDelay(base time.Duration, attempt int) time.Duration {
	base = min(base, 30*time.Second)
	delay := base << min(max(attempt-1, 0), 4)
	return min(delay, 30*time.Second)
}
