// Package search serves GET /api/v1/search: one query across movies, events
// and restaurants in the selected city, grouped by vertical.
//
// Postgres full-text search (tsvector columns + GIN indexes) with prefix
// matching; only when that finds nothing, trigram word similarity (pg_trgm)
// on titles for typos. Ranking, per
// group: exact title, title prefix, full-text rank, trigram similarity.
// Events and restaurants are searched on their rows, which hold approved
// content only; a pending revision is never searchable, and approving it
// re-indexes the row (the vectors are generated columns).
package search

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

type Handler struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewHandler(pool *pgxpool.Pool) *Handler { return &Handler{pool: pool, q: db.New(pool)} }

// TrigramThreshold is the pg_trgm word-similarity cut-off for typo matches,
// which are only tried when full-text search finds nothing. The extension's
// default, 0.6, misses "panir" for "Paneer Palace" (0.50) and "papr lanturn"
// for "The Paper Lantern" (0.44); 0.3 let unrelated words through ("hotel" →
// "… House" 0.33, "monson express" → "Monsoon Strings Live" 0.35). Measured
// on the demo data with 36 queries (see TESTING.md). Set per search with
// SET LOCAL so the trigram GIN indexes are still used.
const TrigramThreshold = "0.4"

// Normalise lower-cases the query, keeps letters, digits and spaces, and
// collapses whitespace ("  Laugh-Track!! " → "laugh track").
func Normalise(q string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(q) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// PrefixQuery turns "laugh tra" into "laugh:* & tra:*" (every word must
// match the start of a word). Input must be Normalise'd.
func PrefixQuery(norm string) string {
	words := strings.Fields(norm)
	for i, w := range words {
		words[i] = w + ":*"
	}
	return strings.Join(words, " & ")
}

// GET /api/v1/search?city=noida&q=laugh&limit=5
func (h *Handler) Search(c *gin.Context) {
	ctx := c.Request.Context()
	raw := c.Query("q")
	norm := Normalise(raw)
	if len([]rune(norm)) < 2 || len(raw) > 64 {
		httpx.Fail(c, http.StatusBadRequest, "query_invalid", "Type 2 to 64 characters")
		return
	}
	city, err := h.q.GetCityBySlug(ctx, c.Query("city"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(c, http.StatusBadRequest, "city_invalid", "Pick a city")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	limit := 5
	if s := c.Query("limit"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v >= 1 && v <= 20 {
			limit = v
		}
	}
	tsq := PrefixQuery(norm)
	var (
		movies      []db.SearchMoviesRow
		events      []db.SearchEventsRow
		restaurants []db.SearchRestaurantsRow
	)
	err = pgx.BeginTxFunc(ctx, h.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL pg_trgm.word_similarity_threshold = "+TrigramThreshold); err != nil {
			return err
		}
		q := h.q.WithTx(tx)
		// Full text first; typo (trigram) matches only when that finds nothing.
		for _, fuzzy := range []bool{false, true} {
			var err error
			if movies, err = q.SearchMovies(ctx, db.SearchMoviesParams{Q: norm, Tsq: tsq, Fuzzy: fuzzy, CityID: city.ID, Lim: int32(limit)}); err != nil {
				return err
			}
			if events, err = q.SearchEvents(ctx, db.SearchEventsParams{Q: norm, Tsq: tsq, Fuzzy: fuzzy, CityID: city.ID, Lim: int32(limit)}); err != nil {
				return err
			}
			if restaurants, err = q.SearchRestaurants(ctx, db.SearchRestaurantsParams{Q: norm, Tsq: tsq, Fuzzy: fuzzy, CityID: city.ID, Lim: int32(limit)}); err != nil {
				return err
			}
			if len(movies)+len(events)+len(restaurants) > 0 {
				break
			}
		}
		return nil
	})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=30")
	c.JSON(http.StatusOK, gin.H{"query": norm, "city": city.Slug, "movies": movies, "events": events, "restaurants": restaurants,
		"total": len(movies) + len(events) + len(restaurants)})
}
