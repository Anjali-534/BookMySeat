// Package catalog serves the public movie catalogue (now showing, showtimes,
// seat maps) and the admin movie list.
package catalog

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
)

// IST is used for "which day is this show on" everywhere.
var IST = time.FixedZone("IST", 5*3600+1800)

type Handler struct{ q *db.Queries }

func NewHandler(q *db.Queries) *Handler { return &Handler{q: q} }

// MovieView is the public shape of a movie (release_date as YYYY-MM-DD).
type MovieView struct {
	ID          uuid.UUID  `json:"id"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Synopsis    string     `json:"synopsis"`
	DurationMin int32      `json:"duration_min"`
	Certificate string     `json:"certificate"`
	Languages   []string   `json:"languages"`
	Genres      []string   `json:"genres"`
	ReleaseDate string     `json:"release_date"`
	PosterURL   *string    `json:"poster_url"`
	BannerURL   *string    `json:"banner_url"`
	Status      string     `json:"status,omitempty"`
	NextShowAt  *time.Time `json:"next_show_at,omitempty"`
}

func movieView(m db.Movie) MovieView {
	return MovieView{
		ID: m.ID, Slug: m.Slug, Title: m.Title, Synopsis: m.Synopsis, DurationMin: m.DurationMin,
		Certificate: m.Certificate, Languages: m.Languages, Genres: m.Genres,
		ReleaseDate: m.ReleaseDate.Format(time.DateOnly), PosterURL: m.PosterUrl, BannerURL: m.BannerUrl, Status: m.Status,
	}
}

// GET /api/v1/cities/:slug/movies
func (h *Handler) CityMovies(c *gin.Context) {
	ctx := c.Request.Context()
	city, err := h.q.GetCityBySlug(ctx, c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	now, err := h.q.ListNowShowingInCity(ctx, city.ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	soon, err := h.q.ListComingSoon(ctx)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	nowV := make([]MovieView, 0, len(now))
	showing := map[uuid.UUID]bool{}
	for _, m := range now {
		next := m.NextShowAt
		showing[m.ID] = true
		nowV = append(nowV, MovieView{
			ID: m.ID, Slug: m.Slug, Title: m.Title, DurationMin: m.DurationMin, Certificate: m.Certificate,
			Languages: m.Languages, Genres: m.Genres, ReleaseDate: m.ReleaseDate.Format(time.DateOnly),
			PosterURL: m.PosterUrl, BannerURL: m.BannerUrl, NextShowAt: &next,
		})
	}
	soonV := make([]MovieView, 0, len(soon))
	for _, m := range soon {
		if showing[m.ID] {
			continue // advance bookings open: already in Now Showing
		}
		soonV = append(soonV, MovieView{
			ID: m.ID, Slug: m.Slug, Title: m.Title, DurationMin: m.DurationMin, Certificate: m.Certificate,
			Languages: m.Languages, Genres: m.Genres, ReleaseDate: m.ReleaseDate.Format(time.DateOnly),
			PosterURL: m.PosterUrl, BannerURL: m.BannerUrl,
		})
	}
	c.Header("Cache-Control", "public, max-age=30")
	c.JSON(http.StatusOK, gin.H{"city": city, "now_showing": nowV, "coming_soon": soonV})
}

// GET /api/v1/movies  (active catalogue; used by the partner show form)
func (h *Handler) ListMovies(c *gin.Context) {
	rows, err := h.q.ListActiveMovies(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	out := make([]MovieView, len(rows))
	for i, m := range rows {
		out[i] = movieView(m)
	}
	c.JSON(http.StatusOK, gin.H{"movies": out})
}

// GET /api/v1/movies/:slug
func (h *Handler) GetMovie(c *gin.Context) {
	m, err := h.q.GetMovieBySlug(c.Request.Context(), c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=60")
	c.JSON(http.StatusOK, gin.H{"movie": movieView(m)})
}

type showtime struct {
	ID             uuid.UUID `json:"id"`
	StartsAt       time.Time `json:"starts_at"`
	Language       string    `json:"language"`
	Format         string    `json:"format"`
	ScreenName     string    `json:"screen_name"`
	MinPricePaise  int64     `json:"min_price_paise"`
	SeatsAvailable int32     `json:"seats_available"`
	SeatCount      int32     `json:"seat_count"`
}

type venueShows struct {
	VenueID uuid.UUID  `json:"venue_id"`
	Name    string     `json:"name"`
	Address string     `json:"address"`
	Shows   []showtime `json:"shows"`
}

// GET /api/v1/movies/:slug/shows?city=noida&date=2026-11-14
func (h *Handler) MovieShows(c *gin.Context) {
	ctx := c.Request.Context()
	m, err := h.q.GetMovieBySlug(ctx, c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	city, err := h.q.GetCityBySlug(ctx, c.Query("city"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(c, http.StatusBadRequest, "city_invalid", "Unknown city")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	dateRows, err := h.q.ListShowDatesForMovieInCity(ctx, db.ListShowDatesForMovieInCityParams{MovieID: m.ID, CityID: city.ID})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	dates := make([]string, len(dateRows))
	for i, d := range dateRows {
		dates[i] = d.Format(time.DateOnly)
	}
	day := c.Query("date")
	if day == "" && len(dates) > 0 {
		day = dates[0]
	}
	venues := []venueShows{}
	if day != "" {
		d, err := time.ParseInLocation(time.DateOnly, day, IST)
		if err != nil {
			httpx.Fail(c, http.StatusBadRequest, "date_invalid", "date must be YYYY-MM-DD")
			return
		}
		rows, err := h.q.ListShowsForMovieInCity(ctx, db.ListShowsForMovieInCityParams{
			MovieID: m.ID, CityID: city.ID, FromTs: d, ToTs: d.AddDate(0, 0, 1),
		})
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		for _, r := range rows {
			if len(venues) == 0 || venues[len(venues)-1].VenueID != r.VenueID {
				venues = append(venues, venueShows{VenueID: r.VenueID, Name: r.VenueName, Address: r.VenueAddress})
			}
			v := &venues[len(venues)-1]
			v.Shows = append(v.Shows, showtime{
				ID: r.ID, StartsAt: r.StartsAt, Language: r.Language, Format: r.Format, ScreenName: r.ScreenName,
				MinPricePaise: r.MinPricePaise, SeatsAvailable: r.SeatsAvailable, SeatCount: r.SeatCount,
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"movie": movieView(m), "city": city, "dates": dates, "date": day, "venues": venues})
}

// GET /api/v1/shows/:showId
func (h *Handler) GetShow(c *gin.Context) {
	id, err := uuid.Parse(c.Param("showId"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	ctx := c.Request.Context()
	s, err := h.q.GetShowDetail(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && s.PartnerStatus != "approved") {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	prices, err := h.q.ListShowPrices(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cats, err := h.q.ListResourceCategories(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"show": gin.H{
		"id": s.ID, "starts_at": s.StartsAt, "ends_at": s.EndsAt, "language": s.Language, "format": s.Format,
		"status": s.Status, "bookable": s.Status == "scheduled" && s.StartsAt.After(time.Now()),
		"movie_title": s.MovieTitle, "movie_slug": s.MovieSlug, "certificate": s.Certificate,
		"duration_min": s.DurationMin, "poster_url": s.PosterUrl,
		"venue_id": s.VenueID, "venue_name": s.VenueName, "venue_address": s.VenueAddress,
		"screen_name": s.ScreenName, "city_slug": s.CitySlug, "city_name": s.CityName,
		"convenience_fee_paise": s.ConvenienceFeePaise,
	}, "prices": priceViews(prices), "categories": cats})
}

// GET /api/v1/shows/:showId/seats and /api/v1/sessions/:sessionId/seats
// (seat map + current status + the layout's categories)
func (h *Handler) SeatMap(c *gin.Context) {
	id, err := uuid.Parse(c.Param("showId") + c.Param("sessionId"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	ctx := c.Request.Context()
	open, err := h.q.SeatsOpen(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if !open {
		httpx.NotFound(c)
		return
	}
	seats, err := h.q.ListShowSeatMap(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cats, err := h.q.ListResourceCategories(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"seats": seats, "categories": cats})
}

// ---------- admin ----------

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type movieReq struct {
	Slug        string   `json:"slug" binding:"required,max=80"`
	Title       string   `json:"title" binding:"required,min=1,max=200"`
	Synopsis    string   `json:"synopsis" binding:"max=4000"`
	DurationMin int32    `json:"duration_min" binding:"required,min=30,max=400"`
	Certificate string   `json:"certificate" binding:"required,oneof=U UA UA7+ UA13+ UA16+ A S"`
	Languages   []string `json:"languages" binding:"required,min=1,max=10,dive,min=2,max=30"`
	Genres      []string `json:"genres" binding:"max=10,dive,min=2,max=30"`
	ReleaseDate string   `json:"release_date" binding:"required"`
	PosterURL   *string  `json:"poster_url" binding:"omitempty,url,startswith=https://,max=500"`
	BannerURL   *string  `json:"banner_url" binding:"omitempty,url,startswith=https://,max=500"`
}

// POST /api/v1/admin/movies
func (h *Handler) AdminCreateMovie(c *gin.Context) {
	var req movieReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if !slugRe.MatchString(req.Slug) {
		httpx.Fail(c, http.StatusBadRequest, "slug_invalid", "Slug must be lowercase letters, digits and dashes")
		return
	}
	rd, err := time.Parse(time.DateOnly, req.ReleaseDate)
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "date_invalid", "release_date must be YYYY-MM-DD")
		return
	}
	if req.Genres == nil {
		req.Genres = []string{}
	}
	m, err := h.q.CreateMovie(c.Request.Context(), db.CreateMovieParams{
		Slug: req.Slug, Title: strings.TrimSpace(req.Title), Synopsis: req.Synopsis, DurationMin: req.DurationMin,
		Certificate: req.Certificate, Languages: req.Languages, Genres: req.Genres, ReleaseDate: rd,
		PosterUrl: req.PosterURL, BannerUrl: req.BannerURL,
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		httpx.Fail(c, http.StatusConflict, "slug_taken", "A movie with this slug already exists")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"movie": movieView(m)})
}

// GET /api/v1/admin/movies
func (h *Handler) AdminListMovies(c *gin.Context) {
	rows, err := h.q.ListMoviesAdmin(c.Request.Context(), db.ListMoviesAdminParams{Lim: 200, Off: 0})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	out := make([]MovieView, len(rows))
	for i, m := range rows {
		out[i] = movieView(m)
	}
	c.JSON(http.StatusOK, gin.H{"movies": out})
}

type movieStatusReq struct {
	Status string `json:"status" binding:"required,oneof=active archived"`
}

// POST /api/v1/admin/movies/:movieId/status
func (h *Handler) AdminSetMovieStatus(c *gin.Context) {
	id, err := uuid.Parse(c.Param("movieId"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	var req movieStatusReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	m, err := h.q.UpdateMovieStatus(c.Request.Context(), db.UpdateMovieStatusParams{ID: id, Status: req.Status})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"movie": movieView(m)})
}

type priceView struct {
	Category string `json:"category"`
	pricing.PriceSplit
}

// priceViews adds the GST split to each GST-inclusive category price.
func priceViews(rows []db.ListShowPricesRow) []priceView {
	out := make([]priceView, len(rows))
	for i, r := range rows {
		out[i] = priceView{Category: r.Category, PriceSplit: pricing.SplitSeatPrice(r.PricePaise)}
	}
	return out
}
