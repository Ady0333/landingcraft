package images

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// unsplashResponse mirrors the relevant part of the Unsplash search response:
// { "results": [ { "urls": { "regular": "..." } }, ... ] }
type unsplashResponse struct {
	Results []struct {
		Urls struct {
			Regular string `json:"regular"`
		} `json:"urls"`
	} `json:"results"`
}

// SearchOne returns a single landscape image URL for the given query. If the
// query yields nothing, it retries with just the first word. Returns "" if no
// image could be found (or the key is missing) so the caller can fall back.
func SearchOne(query string, key string) (string, error) {
	if url := searchFirst(query, key); url != "" {
		return url, nil
	}
	// Retry with just the first word of the query.
	if fields := strings.Fields(query); len(fields) > 1 {
		log.Printf("images: query %q empty, retrying with %q", query, fields[0])
		if url := searchFirst(fields[0], key); url != "" {
			return url, nil
		}
	}
	return "", nil
}

// searchFirst runs a single-result Unsplash search and returns urls.regular of
// the first result, or "" on any failure.
func searchFirst(query string, key string) string {
	if key == "" || strings.TrimSpace(query) == "" {
		return ""
	}

	endpoint := fmt.Sprintf(
		"https://api.unsplash.com/search/photos?query=%s&per_page=1&orientation=landscape",
		url.QueryEscape(query),
	)

	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Client-ID "+key)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("images: Unsplash request error: %v", err)
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("images: Unsplash status %d for query %q", resp.StatusCode, query)
		return ""
	}

	var parsed unsplashResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return ""
	}
	if len(parsed.Results) > 0 {
		return parsed.Results[0].Urls.Regular
	}
	return ""
}

// Search returns up to 5 landscape image URLs matching the query. If the key is
// empty or the request fails for any reason, an empty slice is returned so the
// caller can fall back gracefully.
func Search(query string, key string) ([]string, error) {
	log.Printf("images: fetching images for query: %q", query)

	if key == "" || query == "" {
		log.Printf("images: no key or empty query — skipping Unsplash")
		return []string{}, nil
	}

	endpoint := fmt.Sprintf(
		"https://api.unsplash.com/search/photos?query=%s&per_page=5&orientation=landscape",
		url.QueryEscape(query),
	)
	log.Printf("images: Unsplash URL: %s", endpoint)

	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return []string{}, nil
	}
	req.Header.Set("Authorization", "Client-ID "+key)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("images: Unsplash request error: %v", err)
		return []string{}, nil
	}
	defer resp.Body.Close()

	log.Printf("images: Unsplash status code: %d", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		return []string{}, nil
	}

	var parsed unsplashResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		log.Printf("images: Unsplash decode error: %v", err)
		return []string{}, nil
	}

	// Read result.urls.regular for each result.
	urls := make([]string, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		if r.Urls.Regular != "" {
			urls = append(urls, r.Urls.Regular)
			log.Printf("images: extracted image URL: %s", r.Urls.Regular)
		}
	}

	if len(urls) == 0 {
		log.Printf("images: Unsplash returned 0 results, caller will fall back to picsum")
	}
	return urls, nil
}
