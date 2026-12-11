package api

import (
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xau-signals/go-backend/internal/db"
	"github.com/xau-signals/go-backend/internal/models"
)

const (
	maxDrawingsPerRequest = 500
	maxPointsPerDrawing   = 64
	maxTextLen            = 2000
	maxStyleBytes         = 8192
	maxSymbolLen          = 32
)

type drawingRequest struct {
	ID             string               `json:"id"`
	Symbol         string               `json:"symbol"`
	ToolType       string               `json:"toolType"`
	Points         []models.DrawingPoint `json:"points"`
	Style          map[string]any        `json:"style"`
	Text           string               `json:"text"`
	TimeframeScope string               `json:"timeframeScope"`
	Locked         bool                 `json:"locked"`
	Visible        *bool                `json:"visible"`
	ZIndex         int                  `json:"zIndex"`
}

func (r drawingRequest) toModel() models.Drawing {
	d := models.Drawing{
		ID:             r.ID,
		Symbol:         strings.TrimSpace(r.Symbol),
		ToolType:       r.ToolType,
		Points:         r.Points,
		Style:          r.Style,
		Text:           r.Text,
		TimeframeScope: r.TimeframeScope,
		Locked:         r.Locked,
		ZIndex:         r.ZIndex,
	}
	if d.Style == nil {
		d.Style = map[string]any{}
	}
	if d.TimeframeScope == "" {
		d.TimeframeScope = "all"
	}
	if r.Visible == nil {
		d.Visible = true
	} else {
		d.Visible = *r.Visible
	}
	if d.Points == nil {
		d.Points = []models.DrawingPoint{}
	}
	return d
}

// validateDrawing returns a user-facing message or "" when the payload is valid.
func validateDrawing(d models.Drawing) string {
	if d.Symbol == "" || len(d.Symbol) > maxSymbolLen {
		return "symbol is required and must be 32 characters or fewer"
	}
	if !models.ValidDrawingTool(d.ToolType) {
		return "unknown toolType"
	}
	if len(d.Points) == 0 {
		return "at least one point is required"
	}
	if len(d.Points) > maxPointsPerDrawing {
		return "too many points"
	}
	for _, p := range d.Points {
		if p.Time < 0 || math.IsNaN(p.Price) || math.IsInf(p.Price, 0) || p.Price <= 0 {
			return "invalid point coordinates"
		}
	}
	if len(d.Text) > maxTextLen {
		return "text is too long"
	}
	if len(d.TimeframeScope) > 255 {
		return "timeframeScope is too long"
	}
	return ""
}

func currentUser(c *gin.Context) string {
	if v, ok := c.Get("email"); ok {
		if s, _ := v.(string); s != "" {
			return s
		}
	}
	return ""
}

// GET /api/v1/drawings?symbol=XAUUSD
func (s *server) listDrawings(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	symbol := strings.TrimSpace(c.Query("symbol"))
	if symbol == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "symbol query parameter is required"})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	items, err := s.deps.DB.ListDrawings(ctx, user, symbol)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load drawings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "drawings": items})
}

// POST /api/v1/drawings  (create or update one drawing)
func (s *server) saveDrawing(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	var req drawingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	d := req.toModel()
	if msg := validateDrawing(d); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	saved, err := s.deps.DB.SaveDrawing(ctx, user, d)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save drawing"})
		return
	}
	c.JSON(http.StatusOK, saved)
}

// PUT /api/v1/drawings/:id
func (s *server) updateDrawing(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	var req drawingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	req.ID = c.Param("id")
	d := req.toModel()
	if msg := validateDrawing(d); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	saved, err := s.deps.DB.SaveDrawing(ctx, user, d)
	if errors.Is(err, db.ErrDrawingNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "drawing not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save drawing"})
		return
	}
	c.JSON(http.StatusOK, saved)
}

// DELETE /api/v1/drawings/:id
func (s *server) deleteDrawing(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	err := s.deps.DB.DeleteDrawing(ctx, user, c.Param("id"))
	if errors.Is(err, db.ErrDrawingNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "drawing not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete drawing"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": c.Param("id")})
}

// POST /api/v1/drawings/bulk  { "symbol": "...", "drawings": [ ... ] }
func (s *server) bulkSaveDrawings(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	var req struct {
		Symbol   string           `json:"symbol"`
		Drawings []drawingRequest `json:"drawings"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if len(req.Drawings) > maxDrawingsPerRequest {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many drawings in one request"})
		return
	}
	symbol := strings.TrimSpace(req.Symbol)
	if symbol == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "symbol is required"})
		return
	}
	batch := make([]models.Drawing, 0, len(req.Drawings))
	for _, r := range req.Drawings {
		if r.Symbol == "" {
			r.Symbol = symbol
		}
		d := r.toModel()
		if msg := validateDrawing(d); msg != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		batch = append(batch, d)
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	saved, err := s.deps.DB.BulkSaveDrawings(ctx, user, batch)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save drawings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "drawings": saved})
}

// GET /api/v1/drawings/export?symbol=XAUUSD
func (s *server) exportDrawings(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	symbol := strings.TrimSpace(c.Query("symbol"))
	if symbol == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "symbol query parameter is required"})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	items, err := s.deps.DB.ListDrawings(ctx, user, symbol)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to export drawings"})
		return
	}
	c.Header("Content-Disposition", `attachment; filename="drawings-`+symbol+`.json"`)
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "drawings": items})
}

// POST /api/v1/drawings/import  { "symbol": "...", "drawings": [ ... ] }
// Imported drawings always receive fresh IDs so exports can be re-imported
// repeatedly without PK collisions or cross-user overwrites.
func (s *server) importDrawings(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	var req struct {
		Symbol   string           `json:"symbol"`
		Drawings []drawingRequest `json:"drawings"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if len(req.Drawings) > maxDrawingsPerRequest {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many drawings in one request"})
		return
	}
	symbol := strings.TrimSpace(req.Symbol)
	if symbol == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "symbol is required"})
		return
	}
	batch := make([]models.Drawing, 0, len(req.Drawings))
	for _, r := range req.Drawings {
		r.ID = ""
		if r.Symbol == "" {
			r.Symbol = symbol
		}
		d := r.toModel()
		if msg := validateDrawing(d); msg != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": msg})
			return
		}
		batch = append(batch, d)
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	saved, err := s.deps.DB.BulkSaveDrawings(ctx, user, batch)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to import drawings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "imported": len(saved), "drawings": saved})
}

// ---- Layouts -------------------------------------------------------------

type layoutRequest struct {
	ID     string         `json:"id"`
	Symbol string         `json:"symbol"`
	Name   string         `json:"name"`
	Config map[string]any `json:"config"`
}

// GET /api/v1/layouts?symbol=XAUUSD
func (s *server) listLayouts(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	symbol := strings.TrimSpace(c.Query("symbol"))
	if symbol == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "symbol query parameter is required"})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	items, err := s.deps.DB.ListLayouts(ctx, user, symbol)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load layouts"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"symbol": symbol, "layouts": items})
}

// POST /api/v1/layouts
func (s *server) saveLayout(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	var req layoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Name) == "" || len(req.Name) > 120 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required (max 120 chars)"})
		return
	}
	if req.ID != "" && c.Param("id") != "" {
		req.ID = c.Param("id")
	}
	if req.Config == nil {
		req.Config = map[string]any{}
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	saved, err := s.deps.DB.SaveLayout(ctx, user, models.ChartLayout{
		ID: req.ID, Symbol: strings.TrimSpace(req.Symbol), Name: req.Name, Config: req.Config,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save layout"})
		return
	}
	c.JSON(http.StatusOK, saved)
}

// DELETE /api/v1/layouts/:id
func (s *server) deleteLayout(c *gin.Context) {
	user := currentUser(c)
	if user == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	err := s.deps.DB.DeleteLayout(ctx, user, c.Param("id"))
	if errors.Is(err, db.ErrDrawingNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "layout not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete layout"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": c.Param("id")})
}
