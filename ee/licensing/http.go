package licensing

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const maxUploadBytes = 2*MaxFileBytes + 1<<10

type Handler struct {
	service *Service
	core    *workspaces.Service
	started Enabled
}

func NewHandler(service *Service, core *workspaces.Service, started Enabled) *Handler {
	return &Handler{service: service, core: core, started: started}
}

func (h *Handler) Register(api extension.Routes) {
	api.GET("/license", extension.RoleInstallManager, extension.Read, h.get)
	api.GET("/license/usage", extension.RoleInstallManager, extension.Read, h.usage)
	api.POST("/license", extension.RoleInstallSuperuser, extension.BrowserOnly, h.load)
}

type licenseJSON struct {
	ID       string    `json:"id"`
	Customer string    `json:"customer"`
	Features []Feature `json:"features"`
	Accounts int       `json:"accounts"`
	Trial    bool      `json:"trial"`
	IssuedAt string    `json:"issued_at"`
	StartsAt string    `json:"starts_at"`
	EndsAt   string    `json:"ends_at"`
	Source   Source    `json:"source"`
	LoadedAt string    `json:"loaded_at"`
}

type statusJSON struct {
	State   State        `json:"state"`
	License *licenseJSON `json:"license"`
	Next    *licenseJSON `json:"next"`
	Notices []Problem    `json:"notices"`

	AccountsInUse int     `json:"accounts_in_use"`
	OverSince     *string `json:"over_limit_since"`
	ReadOnly      bool    `json:"read_only"`
	ReadOnlyFrom  *string `json:"read_only_from"`
}

func newLicenseJSON(h *Held) *licenseJSON {
	if h == nil {
		return nil
	}
	return &licenseJSON{
		ID:       h.ID,
		Customer: h.Customer,
		Features: h.Features,
		Accounts: h.Accounts,
		Trial:    h.Trial,
		IssuedAt: httpapi.FormatTime(h.IssuedAt),
		StartsAt: httpapi.FormatTime(h.StartsAt),
		EndsAt:   httpapi.FormatTime(h.EndsAt),
		Source:   h.Source,
		LoadedAt: httpapi.FormatTime(h.LoadedAt),
	}
}

func (h *Handler) answer(c *gin.Context, status Status) {
	notices := append([]Problem{}, status.Notices...)
	if status.Enabled() != h.started {
		notices = append(notices, *restartNeeded)
	}
	c.JSON(http.StatusOK, statusJSON{State: status.State, License: newLicenseJSON(status.Current), Next: newLicenseJSON(status.Next), Notices: notices,
		AccountsInUse: status.Accounts.InUse, OverSince: httpapi.FormatOptionalTime(status.Accounts.OverSince), ReadOnly: status.ReadOnly, ReadOnlyFrom: httpapi.FormatOptionalTime(status.ReadOnlyFrom),
	})
}

func (h *Handler) get(c *gin.Context) {
	status, err := h.service.Status(c.Request.Context())
	if !h.core.Answered(c, "read the license", err) {
		h.answer(c, status)
	}
}

type workspaceUsageJSON struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Accounts int    `json:"accounts"`
}

type usageJSON struct {
	AccountsInUse    int                  `json:"accounts_in_use"`
	Idle             int                  `json:"idle"`
	WithoutWorkspace int                  `json:"without_workspace"`
	Workspaces       []workspaceUsageJSON `json:"workspaces"`
}

func (h *Handler) usage(c *gin.Context) {
	report, err := h.service.Usage(c.Request.Context())
	if h.core.Answered(c, "read the account usage", err) {
		return
	}
	body := usageJSON{AccountsInUse: report.InUse, Idle: report.Idle, WithoutWorkspace: report.WithoutWorkspace, Workspaces: []workspaceUsageJSON{}}
	for _, w := range report.Workspaces {
		body.Workspaces = append(body.Workspaces, workspaceUsageJSON(w))
	}
	c.JSON(http.StatusOK, body)
}

type loadRequest struct {
	File string `json:"file"`
}

func (h *Handler) load(c *gin.Context) {
	var req loadRequest
	if !httpapi.DecodeBody(c, &req, maxUploadBytes) {
		return
	}
	status, err := h.service.Load(c.Request.Context(), []byte(req.File))
	if problem, ok := problemOf(err); ok {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, gin.H{"error": problem.Error(), "code": "invalid_license", "reason": problem.Code})
		return
	}
	if !h.core.Answered(c, "load a license", err) {
		h.answer(c, status)
	}
}
