package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"oksana-vpn-wireguard/internal/config"
	"oksana-vpn-wireguard/internal/installer"
	"oksana-vpn-wireguard/internal/wireguard"
)

type Handler struct {
	cfg       *config.Config
	installer *installer.Service
	wg        *wireguard.Service
	logger    *slog.Logger
	router    chi.Router
}

type createClientRequest struct {
	Name string `json:"name"`
}

type clientConfigResponse struct {
	Name   string `json:"name"`
	Config string `json:"config"`
}

func NewHandler(cfg *config.Config, installerService *installer.Service, wgService *wireguard.Service, logger *slog.Logger) *Handler {
	h := &Handler{
		cfg:       cfg,
		installer: installerService,
		wg:        wgService,
		logger:    logger,
		router:    chi.NewRouter(),
	}

	h.registerRoutes()

	return h
}

func (h *Handler) Router() chi.Router {
	return h.router
}

func (h *Handler) registerRoutes() {
	h.router.Use(h.loggingMiddleware)
	h.router.Use(h.basicAuthMiddleware)

	h.router.Post("/api/v1/install", h.handleInstall)
	h.router.Post("/api/v1/clients", h.handleCreateClient)
	h.router.Get("/api/v1/clients", h.handleListClients)
	h.router.Get("/api/v1/clients/{name}/config", h.handleGetClientConfig)
	h.router.Delete("/api/v1/clients/{name}", h.handleDeleteClient)
	h.router.Post("/api/v1/clients/{name}/disable", h.handleDisableClient)
	h.router.Post("/api/v1/clients/{name}/enable", h.handleEnableClient)
	h.router.Get("/api/v1/status", h.handleStatus)
}

func (h *Handler) handleInstall(w http.ResponseWriter, r *http.Request) {
	if err := h.installer.Install(r.Context()); err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	var req createClientRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}

	client, err := h.wg.CreateClient(r.Context(), req.Name)
	if err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusCreated, client)
}

func (h *Handler) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	if err := h.wg.DeleteClient(r.Context(), chi.URLParam(r, "name")); err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) handleGetClientConfig(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")

	config, err := h.wg.GetClientConfig(r.Context(), name)
	if err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, clientConfigResponse{
		Name:   name,
		Config: config,
	})
}

func (h *Handler) handleDisableClient(w http.ResponseWriter, r *http.Request) {
	client, err := h.wg.DisableClient(r.Context(), chi.URLParam(r, "name"))
	if err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, client)
}

func (h *Handler) handleEnableClient(w http.ResponseWriter, r *http.Request) {
	client, err := h.wg.EnableClient(r.Context(), chi.URLParam(r, "name"))
	if err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, client)
}

func (h *Handler) handleListClients(w http.ResponseWriter, r *http.Request) {
	clients, err := h.wg.ListClients(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]any{"clients": clients})
}

func (h *Handler) handleStatus(w http.ResponseWriter, r *http.Request) {
	status, err := h.wg.GetStatus(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, status)
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	var statusErr *wireguard.StatusError
	if errors.As(err, &statusErr) {
		h.writeJSON(w, statusErr.Code, map[string]string{"error": statusErr.Message})
		return
	}

	h.logger.Error("request failed", "error", err)
	h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
