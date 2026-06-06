package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gorilla/mux"

	"landingcraft/internal/ai"
	"landingcraft/internal/images"
	"landingcraft/internal/session"
	"landingcraft/internal/zipper"
)

// Handler holds the dependencies shared across HTTP handlers.
type Handler struct {
	Store  *session.Store
	GemKey string
	UnsKey string
}

// New constructs a Handler.
func New(store *session.Store, gemKey, unsKey string) *Handler {
	return &Handler{Store: store, GemKey: gemKey, UnsKey: unsKey}
}

type generateRequest struct {
	Prompt            string   `json:"prompt"`
	Style             string   `json:"style"`
	Sections          []string `json:"sections"`
	UseUploadedImages bool     `json:"useUploadedImages"`
	CustomTheme       string   `json:"customTheme"`
}

type generateResponse struct {
	SessionID  string `json:"sessionId"`
	HTML       string `json:"html"`
	TokenCount int    `json:"tokenCount"`
}

type editRequest struct {
	SessionID   string `json:"sessionId"`
	Instruction string `json:"instruction"`
}

type editResponse struct {
	HTML string `json:"html"`
}

type rollbackResponse struct {
	HTML string `json:"html"`
}

// writeJSON serializes v as a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError sends a JSON error payload.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// estimateTokens gives a rough token count (~4 chars per token).
func estimateTokens(s string) int {
	return len(s) / 4
}

// fillerPhrases are stripped from the front of a prompt to isolate the subject.
// Longest phrases first so "a landing page for" wins over "for".
var fillerPhrases = []string{
	"a landing page for", "the landing page for", "landing page for",
	"a website for", "the website for", "website for",
	"a web page for", "web page for", "a page for", "page for",
	"a site for", "site for",
	"make me a", "make me", "make a", "build me a", "build me", "build a",
	"create me a", "create a", "design me a", "design a", "generate a",
	"i want a", "i need a", "a", "an", "the",
}

// subjectModifiers turn a bare subject into varied but on-topic photo queries.
var subjectModifiers = []string{"", "close up", "professional", "modern interior", "lifestyle"}

// extractSubject strips filler phrases from the prompt and returns the core
// business/product subject, e.g.
// "a landing page for a luxury car dealership" -> "luxury car dealership".
func extractSubject(prompt string) string {
	s := strings.ToLower(strings.TrimSpace(prompt))
	// Repeatedly peel off any leading filler phrase.
	changed := true
	for changed {
		changed = false
		for _, p := range fillerPhrases {
			if s == p {
				s = ""
				changed = true
				break
			}
			if strings.HasPrefix(s, p+" ") {
				s = strings.TrimSpace(s[len(p):])
				changed = true
				break
			}
		}
	}
	// Cap the subject to the first 4 meaningful words to keep queries tight.
	words := strings.Fields(s)
	if len(words) > 4 {
		words = words[:4]
	}
	subject := strings.Join(words, " ")
	if subject == "" {
		subject = "modern business"
	}
	return subject
}

// extractImageQueries returns 5 specific, subject-tailored Unsplash search
// queries derived from the user's prompt.
func extractImageQueries(userPrompt string) []string {
	subject := extractSubject(userPrompt)
	queries := make([]string, 0, len(subjectModifiers))
	for _, m := range subjectModifiers {
		q := subject
		if m != "" {
			q = subject + " " + m
		}
		queries = append(queries, q)
	}
	return queries
}

// seedFor builds a URL-safe picsum seed from a query string.
func seedFor(query string) string {
	seed := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, strings.ToLower(query))
	if seed == "" {
		seed = "image"
	}
	return seed
}

// fetchImages resolves the 5 subject queries to image URLs. Each query is
// searched individually on Unsplash (1 image each); any query that fails falls
// back to a deterministic picsum photo seeded from the query words, so the
// result is always 5 images that are as relevant as possible.
func (h *Handler) fetchImages(userPrompt string) []string {
	queries := extractImageQueries(userPrompt)
	urls := make([]string, 0, len(queries))
	for _, q := range queries {
		u, _ := images.SearchOne(q, h.UnsKey)
		if u == "" {
			u = fmt.Sprintf("https://picsum.photos/seed/%s/1400/900", seedFor(q))
			log.Printf("images: query %q -> picsum fallback %s", q, u)
		} else {
			log.Printf("images: query %q -> %s", q, u)
		}
		urls = append(urls, u)
	}
	return urls
}

// validateHTML returns an empty string if the generated HTML looks complete and
// valid, otherwise a user-facing error message describing the problem.
func validateHTML(html string) string {
	lower := strings.ToLower(html)

	if !strings.Contains(lower, "<!doctype html") {
		return "Generation failed: invalid HTML returned"
	}

	// Require at least 3 of these structural markers.
	markers := []string{"<img", "<section", "<div", "three.min.js"}
	hits := 0
	for _, m := range markers {
		if strings.Contains(lower, m) {
			hits++
		}
	}
	if hits < 3 {
		return "Generation failed: invalid HTML returned"
	}

	if len(html) < 5000 {
		return "Generation failed: output too short, try again"
	}

	return ""
}

// Generate handles POST /api/generate.
func (h *Handler) Generate(w http.ResponseWriter, r *http.Request) {
	var req generateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}
	if req.Style == "Custom" && strings.TrimSpace(req.CustomTheme) == "" {
		writeError(w, http.StatusBadRequest, "Please describe your custom theme")
		return
	}

	// Only fetch stock imagery when the user wants AI images. Each of the 5
	// subject-specific queries resolves to one relevant image.
	var imageURLs []string
	if !req.UseUploadedImages {
		imageURLs = h.fetchImages(req.Prompt)
	}
	log.Printf("generate: useUploadedImages=%v style=%q sections=%v", req.UseUploadedImages, req.Style, req.Sections)
	log.Printf("generate: passing %d images to Gemini: %v", len(imageURLs), imageURLs)

	html, err := ai.GeneratePage(h.GemKey, req.Prompt, imageURLs, req.Style, req.Sections, req.CustomTheme)
	if err != nil {
		writeError(w, http.StatusBadGateway, "generation failed: "+err.Error())
		return
	}

	// Validate the model output before storing it.
	if msg := validateHTML(html); msg != "" {
		log.Printf("generate: validation failed (%s). Raw Gemini response:\n%s", msg, html)
		writeError(w, http.StatusInternalServerError, msg)
		return
	}

	sess := h.Store.Create()
	h.Store.UpdateHTML(sess.ID, html)
	h.Store.AddMessage(sess.ID, session.Message{Role: "user", Content: req.Prompt})
	h.Store.AddMessage(sess.ID, session.Message{Role: "assistant", Content: "[generated the initial page]"})

	writeJSON(w, http.StatusOK, generateResponse{
		SessionID:  sess.ID,
		HTML:       html,
		TokenCount: estimateTokens(html),
	})
}

// Edit handles POST /api/edit.
func (h *Handler) Edit(w http.ResponseWriter, r *http.Request) {
	var req editRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Instruction) == "" {
		writeError(w, http.StatusBadRequest, "instruction is required")
		return
	}

	sess, ok := h.Store.Get(req.SessionID)
	if !ok {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	html, err := ai.EditPage(h.GemKey, sess.HTML, req.Instruction, sess.History)
	if err != nil {
		writeError(w, http.StatusBadGateway, "edit failed: "+err.Error())
		return
	}

	h.Store.AddMessage(sess.ID, session.Message{Role: "user", Content: req.Instruction})
	h.Store.UpdateHTML(sess.ID, html)
	h.Store.AddMessage(sess.ID, session.Message{Role: "assistant", Content: "[applied the edit]"})

	writeJSON(w, http.StatusOK, editResponse{HTML: html})
}

// Download handles GET /api/download/{id}.
func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	sess, ok := h.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	zipBytes, err := zipper.CreateZip(id, sess.HTML)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to build zip")
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="landingcraft-%s.zip"`, id))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
}

// Rollback handles POST /api/rollback/{id}.
func (h *Handler) Rollback(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	if _, ok := h.Store.Get(id); !ok {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	html := h.Store.Rollback(id)
	writeJSON(w, http.StatusOK, rollbackResponse{HTML: html})
}
