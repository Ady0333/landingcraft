# LandingCraft

AI-powered landing page generator. Describe what you want and LandingCraft uses
Gemini to generate copy and structure, pulls matching imagery from Unsplash, and
packages a ready-to-ship static landing page you can download as a zip.

## Stack

- **Backend:** Go 1.22 (`net/http` + [gorilla/mux](https://github.com/gorilla/mux) router)
- **Frontend:** Vanilla JS, HTML, CSS (served from `static/`)
- **AI:** Google Gemini API
- **Images:** Unsplash API
- **Config:** [godotenv](https://github.com/joho/godotenv) for `.env` loading
- **CORS:** [rs/cors](https://github.com/rs/cors)

## Project structure

```
landingcraft/
├── cmd/server/main.go          # application entrypoint
├── internal/handlers/          # HTTP handlers
├── internal/ai/                # Gemini client
├── internal/images/            # Unsplash client
├── internal/session/           # in-memory session store
├── internal/zipper/            # zip packaging
└── static/                     # frontend assets
```

## Setup

1. Clone the repo and copy the example environment file:

   ```bash
   cp .env.example .env
   ```

2. Fill in your API keys in `.env`:

   - `GEMINI_API_KEY` — Google Gemini API key (required for generation)
   - `GEMINI_MODEL` — Gemini model to use (default `gemini-2.5-flash`)
   - `UNSPLASH_ACCESS_KEY` — Unsplash access key (optional; falls back to keyless
     `picsum.photos` images when absent or invalid)
   - `PORT` — port to serve on (default `8080`)
   - `SESSION_TTL_MINUTES` — session lifetime in minutes (default `120`)

3. Install dependencies:

   ```bash
   go mod tidy
   ```

4. Build and run:

   ```bash
   go build ./...
   go run ./cmd/server
   ```

   The app will be available at `http://localhost:8080`.
