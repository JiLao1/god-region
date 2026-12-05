package httpapi

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/godregion/server/internal/auth"
	"github.com/godregion/server/internal/chat"
	"github.com/godregion/server/internal/ddl"
	"github.com/godregion/server/internal/idem"
	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/release"
	"github.com/godregion/server/internal/schedule"
	synclog "github.com/godregion/server/internal/sync"
)

// Server wires the HTTP surface to the services.
type Server struct {
	db       *sql.DB
	auth     *auth.Service
	sched    *schedule.Store
	ddl      *ddl.Store
	chat     *chat.Store
	media    *media.Store
	mediaDB  *media.Registry
	sync     *synclog.Store
	idem     *idem.Store
	releases *release.Store
	hub      *chat.Hub

	loginLimiter    *rateLimiter
	registerLimiter *rateLimiter
	uploadLimiter   *rateLimiter
}

// Options configures the server.
type Options struct {
	DB       *sql.DB
	Auth     *auth.Service
	Sched    *schedule.Store
	DDL      *ddl.Store
	Chat     *chat.Store
	Media    *media.Store
	MediaDB  *media.Registry
	Sync     *synclog.Store
	Idem     *idem.Store
	Releases *release.Store
	Hub      *chat.Hub
}

// New builds the HTTP server.
func New(opts Options) *Server {
	if opts.DDL == nil {
		opts.DDL = ddl.NewStore(opts.DB)
	}
	hub := opts.Hub
	if hub == nil {
		hub = chat.NewHub()
	}
	return &Server{
		db:       opts.DB,
		auth:     opts.Auth,
		sched:    opts.Sched,
		ddl:      opts.DDL,
		chat:     opts.Chat,
		media:    opts.Media,
		mediaDB:  opts.MediaDB,
		sync:     opts.Sync,
		idem:     opts.Idem,
		releases: opts.Releases,
		hub:      hub,
		// The unauthenticated write paths are the ones worth limiting.
		loginLimiter:    newRateLimiter(10, time.Minute),
		registerLimiter: newRateLimiter(5, time.Minute),
		// Uploads are capped per minute because each costs disk and CPU.
		uploadLimiter: newRateLimiter(60, time.Minute),
	}
}

// Hub exposes the connection hub so other packages can publish events.
func (s *Server) Hub() *chat.Hub { return s.hub }

// Routes returns the router with every documented endpoint mounted.
func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	// Generous but bounded: a 20 MiB upload over a mobile link legitimately
	// takes a while, yet a stuck request must not hold a slot forever.
	r.Use(requestTimeout(120 * time.Second))
	r.Use(sameSiteBody)

	// Health checks are unauthenticated and reveal only liveness and readiness.
	r.Get("/healthz", s.handleHealth)
	r.Get("/readyz", s.handleReady)

	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/auth", func(r chi.Router) {
			r.With(limit(s.registerLimiter)).Post("/register", s.handleRegister)
			r.With(limit(s.loginLimiter)).Post("/login", s.handleLogin)
			r.Post("/refresh", s.handleRefresh)
			r.Group(func(r chi.Router) {
				r.Use(s.requireAuth)
				r.Post("/logout", s.handleLogout)
				r.Post("/logout-all", s.handleLogoutAll)
			})
		})

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)
			r.Get("/ws", s.handleWS)
		})

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)

			r.Get("/me", s.handleGetMe)
			r.Patch("/me", s.handlePatchMe)
			r.Put("/me/avatar", s.handleSetAvatar)
			r.Delete("/me/avatar", s.handleSetAvatar)
			r.Post("/me/change-password", s.handleChangePassword)
			r.Get("/me/sessions", s.handleListSessions)
			r.Delete("/me/sessions/{id}", s.handleRevokeSession)

			r.Get("/members", s.handleListMembers)

			// Schedule
			r.Get("/terms", s.handleListTerms)
			r.Get("/terms/{id}/usage", s.handleTermUsage)
			r.Get("/bell-schedules", s.handleListBellSchedules)
			r.Get("/schedules", s.handleListSchedules)
			r.Get("/schedules/{id}", s.handleGetSchedule)
			r.Post("/schedules/validate", s.handleValidateImport)
			r.Put("/me/schedules/{termID}", s.handlePutMySchedule)
			r.Get("/me/schedules/{termID}/previous", s.handlePreviousSchedule)
			r.Post("/me/schedules/{termID}/restore", s.handleRestoreSchedule)
			r.Get("/course-matches", s.handleCourseMatches)
			r.Post("/availability/query", s.handleAvailability)

			// Media
			r.With(limit(s.uploadLimiter)).Post("/media/uploads", s.handleCreateUpload)
			r.With(limit(s.uploadLimiter)).Put("/media/uploads/{id}/content", s.handleUploadContent)
			r.Delete("/media/uploads/{id}", s.handleCancelUpload)
			r.Get("/media/{id}", s.handleGetMedia)
			r.Get("/media/{id}/thumbnail", s.handleGetMedia)

			// Assignment deadlines and per-member completion.
			r.Get("/ddl", s.handleListDDL)
			r.Post("/ddl", s.handleCreateDDL)
			r.Put("/ddl/{id}", s.handleEditDDL)
			r.Put("/ddl/{id}/completion", s.handleCompleteDDL)
			r.Delete("/ddl/{id}", s.handleDeleteDDL)

			// Chat
			r.Get("/chat/room", s.handleGetRoom)
			r.Get("/chat/messages", s.handleListMessages)
			r.Post("/chat/messages", s.handleSendMessage)
			r.Post("/chat/messages/{id}/recall", s.handleRecallMessage)
			r.Put("/chat/read-state", s.handleSetReadState)

			// Sync
			r.Get("/sync", s.handleSync)

			// App updates: every member needs these, since all four phones
			// upgrade through this path.
			r.Get("/releases/latest", s.handleLatestRelease)
			r.Get("/releases/{id}/apk", s.handleDownloadAPK)
		})

		// Owner-only administration.
		r.Group(func(r chi.Router) {
			r.Use(s.requireOwner)
			r.Post("/invites", s.handleCreateInvite)
			r.Post("/terms", s.handleCreateTerm)
			r.Patch("/terms/{id}", s.handleUpdateTerm)
			r.Post("/bell-schedules", s.handleCreateBellSchedule)
			r.Post("/members/{id}/disable", s.handleDisableMember)
			r.Post("/admin/chat/messages/{id}/remove", s.handleAdminRemoveMessage)
			r.Get("/admin/status", s.handleAdminStatus)
			r.Get("/releases", s.handleListReleases)
		})
	})

	return r
}
