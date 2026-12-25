// Package gui serves the embedded MyGo interface on a private loopback port.
package gui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Eurekaimer/yuri_scraper/internal/app"
	"github.com/Eurekaimer/yuri_scraper/internal/library"
	"github.com/Eurekaimer/yuri_scraper/internal/scraper"
	"github.com/Eurekaimer/yuri_scraper/internal/search"
	"github.com/Eurekaimer/yuri_scraper/internal/search/sites"
	"github.com/egoist/mygo"
)

//go:embed index.html app.css app.js
var assets embed.FS

func Run(parent context.Context, service *app.Service, output io.Writer, open bool) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	host, token := listener.Addr().String(), rand.Text()
	url := "http://" + host + "/#token=" + token
	srv := &http.Server{
		Handler:     handler(ctx, service, host, token),
		BaseContext: func(net.Listener) context.Context { return ctx },
		ReadTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10,
	}
	stopped := make(chan error, 1)
	go func() {
		err := srv.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		stopped <- err
		cancel()
	}()
	if open {
		// MyGo owns the main thread. Closing the last window also ends the
		// private server and any running task, preserving its checkpoints.
		mygo.App.SetName("YURI")
		mygo.App.WhenReady(func() {
			mygo.NewWindow(mygo.WindowOptions{
				Title: "YURI", URL: url, Width: 1060, Height: 720,
				MinWidth: 420, MinHeight: 480, BackgroundColor: "#ffffff",
			})
		})
		stop := context.AfterFunc(ctx, mygo.App.Quit)
		err = mygo.App.Run()
		stop()
		cancel()
	} else {
		fmt.Fprintln(output, "YURI · 仅限本机，请勿分享链接。按 Ctrl+C 停止：", url)
		<-ctx.Done()
	}
	// Jobs outlive the POST that started them, but must not outlive the server.
	cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if shutdownErr := srv.Shutdown(cleanup); shutdownErr != nil {
		_ = srv.Close()
		err = errors.Join(err, shutdownErr)
	}
	return errors.Join(err, <-stopped, service.Wait(cleanup))
}

func handler(ctx context.Context, service *app.Service, host, token string) http.Handler {
	files := http.FileServerFS(assets)
	api := &session{ctx, service, service.Search.Registry().Get(sites.SourceYamibo).(*sites.Yamibo)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
		if origin := r.Header.Get("Origin"); r.Host != host || (origin != "" && origin != "http://"+host) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"请使用终端中本次启动的完整链接"}`)
			return
		}
		result, err := api.handle(r)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			result = map[string]string{"error": err.Error()}
		} else if result == nil {
			result = struct{}{}
		}
		_ = json.NewEncoder(w).Encode(result)
	})
}

type session struct {
	ctx     context.Context
	service *app.Service
	yamibo  *sites.Yamibo
}

func (s *session) handle(r *http.Request) (any, error) {
	service := s.service
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/api/status":
			return map[string]any{"authenticated": s.yamibo.IsAuthenticated(), "verifying": s.yamibo.Verifying(), "format": service.Config.Format, "task": service.Snapshot()}, nil
		case "/api/library":
			entries, err := service.Library()
			if err != nil {
				return nil, err
			}
			rows := make([]map[string]any, 0, len(entries))
			for _, e := range entries {
				rows = append(rows, map[string]any{"id": e.ID, "title": e.Title, "author": e.Author, "source": e.SiteName, "format": e.Format, "state": e.State, "chapters": e.Chapters, "missing": e.Missing, "retryable": e.BookURL != "" && e.SiteName != ""})
			}
			return rows, nil
		}
	}
	if r.Method != http.MethodPost {
		return nil, errors.New("不支持的请求")
	}
	var req struct {
		Source, Query, Username, Password, URL, Title, ID string
		Level                                             int
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("无效的请求内容")
	}
	switch r.URL.Path {
	case "/api/login":
		if task := service.Snapshot(); task.ID != "" && !task.Terminal() {
			return nil, app.ErrBusy
		}
		return nil, s.yamibo.Login(r.Context(), req.Username, req.Password)
	case "/api/search", "/api/download":
		var source string
		switch req.Source {
		case "52shuku", sites.Source52Shuku:
			source = sites.Source52Shuku
		case "yamibo", sites.SourceYamibo:
			source = sites.SourceYamibo
			if !s.yamibo.IsAuthenticated() {
				return nil, errors.New("请先登录百合会")
			}
		default:
			return nil, errors.New("未知书源")
		}
		if r.URL.Path == "/api/search" {
			query := strings.TrimSpace(req.Query)
			if query == "" {
				return nil, errors.New("请输入书名或作者")
			}
			books, err := service.Search.SearchSite(r.Context(), source, query)
			if books == nil {
				books = []search.SearchResult{}
			}
			return books, err
		}
		book, err := service.ResolveBook(r.Context(), source, req.URL, req.Title)
		if err != nil {
			return nil, err
		}
		cfg := service.Config.Yamibo
		_, err = service.Start(s.ctx, book, search.ChapterPlanOptions{MaxScanPages: cfg.MaxScanPages, MinPostChars: cfg.MinPostChars})
		return nil, err
	case "/api/open", "/api/retry":
		entries, err := service.Library()
		if err != nil {
			return nil, err
		}
		entry, err := library.Find(entries, req.ID)
		if err != nil {
			return nil, err
		}
		if r.URL.Path == "/api/open" {
			return nil, library.Open(entry)
		}
		if entry.SiteName == sites.SourceYamibo && !s.yamibo.IsAuthenticated() {
			return nil, errors.New("请先登录百合会，再从书库回填")
		}
		_, err = service.Retry(s.ctx, entry.ID)
		return nil, err
	case "/api/cancel":
		service.Cancel()
	case "/api/speed":
		profiles := scraper.SpeedProfiles()
		if req.Level < 1 || req.Level > len(profiles) {
			return nil, errors.New("请选择 1–5 档")
		}
		service.SetSpeed(profiles[req.Level-1])
	default:
		return nil, errors.New("未知操作")
	}
	return nil, nil
}
