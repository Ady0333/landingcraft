package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"landingcraft/internal/session"
)

// geminiClient is the primary HTTP client (long timeout for big generations).
var geminiClient = &http.Client{Timeout: 180 * time.Second}

// geminiRetryClient is used for the shorter, reduced-prompt retry attempt.
var geminiRetryClient = &http.Client{Timeout: 120 * time.Second}

// errGeminiTimeout is returned (key-free) when a request exceeds its deadline.
var errGeminiTimeout = fmt.Errorf("Gemini API timeout — please try again")

// sanitize removes API keys and bearer tokens from a string so they are never
// leaked to the frontend.
func sanitize(s string) string {
	// Strip query param keys
	s = regexp.MustCompile(`key=[^&\s"]+`).ReplaceAllString(s, "key=REDACTED")
	// Strip Bearer tokens
	s = regexp.MustCompile(`Bearer [^\s"]+`).ReplaceAllString(s, "Bearer REDACTED")
	return s
}

// isTimeoutErr reports whether err is a network/context timeout.
func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "deadline exceeded") || strings.Contains(s, "Timeout")
}

// callGemini sends a generateContent request to the Gemini API and returns the
// model's text content. All returned errors are key-free.
func callGemini(client *http.Client, systemPrompt, userPrompt string) (string, error) {
	type Part struct {
		Text string `json:"text"`
	}
	type Content struct {
		Role  string `json:"role"`
		Parts []Part `json:"parts"`
	}
	type GenerationConfig struct {
		MaxOutputTokens int     `json:"maxOutputTokens"`
		Temperature     float64 `json:"temperature"`
	}
	type Request struct {
		Contents         []Content        `json:"contents"`
		GenerationConfig GenerationConfig `json:"generationConfig"`
	}
	type Part2 struct {
		Text string `json:"text"`
	}
	type Content2 struct {
		Parts []Part2 `json:"parts"`
	}
	type Candidate struct {
		Content Content2 `json:"content"`
	}
	type Response struct {
		Candidates []Candidate `json:"candidates"`
		Error      *struct {
			Message string `json:"message"`
		} `json:"error"`
	}

	fullPrompt := systemPrompt + "\n\n" + userPrompt

	reqBody := Request{
		Contents: []Content{
			{Role: "user", Parts: []Part{{Text: fullPrompt}}},
		},
		GenerationConfig: GenerationConfig{
			MaxOutputTokens: 16000,
			Temperature:     0.7,
		},
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal error: %w", err)
	}

	model := os.Getenv("GEMINI_MODEL")
	apiKey := os.Getenv("GEMINI_API_KEY")
	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", model, apiKey)

	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("request build error: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		if isTimeoutErr(err) {
			return "", errGeminiTimeout
		}
		return "", fmt.Errorf("http error: %s", sanitize(err.Error()))
	}
	defer resp.Body.Close()

	var geminiResp Response
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return "", fmt.Errorf("decode error: %w", err)
	}

	if geminiResp.Error != nil {
		return "", fmt.Errorf("gemini error: %s", geminiResp.Error.Message)
	}
	if len(geminiResp.Candidates) == 0 {
		return "", fmt.Errorf("gemini returned no candidates")
	}

	html := strings.TrimSpace(geminiResp.Candidates[0].Content.Parts[0].Text)

	// Strip markdown fences if present
	if strings.HasPrefix(html, "```html") {
		html = strings.TrimPrefix(html, "```html")
		html = strings.TrimSuffix(html, "```")
		html = strings.TrimSpace(html)
	} else if strings.HasPrefix(html, "```") {
		html = strings.TrimPrefix(html, "```")
		html = strings.TrimSuffix(html, "```")
		html = strings.TrimSpace(html)
	}

	return html, nil
}

// generateSystemPrompt is the fixed system instruction for new-page generation.
// Written to be extremely prescriptive — Llama 3.3 70B follows concrete CSS and
// explicit structure far better than loose descriptions.
const generateSystemPrompt = `You are an expert frontend developer. Output ONLY a single complete HTML file. No explanations. No markdown. No code fences. The response must begin with <!DOCTYPE html> and end with </html>.

You will be penalized for:
- Any blank or black sections
- Missing styles on any element
- Unstyled default browser HTML (blue links, bullet points, Times New Roman)
- Missing images
- Lorem ipsum text
- Output shorter than 7000 characters

REQUIRED STRUCTURE — generate ALL of these in order:

1. <head> with:
   - <meta charset="UTF-8">
   - <meta name="viewport" content="width=device-width, initial-scale=1.0">
   - Google Fonts link (choose fonts matching the style)
   - AOS CSS: <link href="https://unpkg.com/aos@2.3.1/dist/aos.css" rel="stylesheet">
   - <style> block with ALL page CSS using CSS variables defined in :root

2. NAVIGATION — sticky top bar:
   <nav style="position:fixed;top:0;left:0;right:0;z-index:999;display:flex;align-items:center;justify-content:space-between;padding:16px 40px;background:[theme-bg-color];">
   - Logo left, nav links center/right, CTA button far right
   - ALL nav links must have color, text-decoration:none, and font styling — NO default blue links

3. HERO SECTION — must be 100vh:
   <section style="min-height:100vh;display:flex;align-items:center;justify-content:center;position:relative;overflow:hidden;background:[theme-gradient-or-color];padding-top:80px;">
   - Canvas for Three.js with id="hero-canvas" style="position:absolute;top:0;left:0;width:100%;height:100%;z-index:0;"
   - Content div with position:relative;z-index:1;text-align:center;
   - H1 headline (compelling, not placeholder) with explicit font-size, color, font-weight
   - Subtitle paragraph with explicit color (NOT default black)
   - Two styled buttons — primary (filled) and secondary (outline)
   - Image 1 placed here as background or hero visual

4. FEATURES SECTION:
   <section style="padding:100px 40px;background:[theme-surface-color];">
   - Section headline centered
   - Grid of exactly 3 cards: display:grid;grid-template-columns:repeat(3,1fr);gap:32px;
   - Each card: background, border-radius, padding:32px, box-shadow — fully styled
   - Each card has: an emoji icon (large, 2.5rem), bold title, description paragraph
   - Image 2 placed in this section

5. STATS BAR:
   <section style="padding:60px 40px;background:[theme-accent-color];">
   - 4 stats in a flex row: justify-content:space-around;
   - Each stat: big number (font-size:3rem, bold, color:white or contrast color), label below

6. TESTIMONIALS:
   <section style="padding:100px 40px;background:[theme-bg-color];">
   - 3 cards in a grid, each with: quote text, author name, author role, star rating (★★★★★)
   - Image 3 used as background or decorative element

7. PRICING:
   <section style="padding:100px 40px;background:[theme-surface-color];">
   - 3 pricing tiers side by side
   - Middle card is "highlighted" (different background, slightly larger)
   - Each card: plan name, price ($/month), 5 feature bullet points (styled, not default bullets), CTA button

8. CTA SECTION:
   <section style="padding:100px 40px;text-align:center;background:[theme-gradient];">
   - Bold headline
   - Email input + submit button styled inline
   - Image 4 or 5 as background with overlay

9. FOOTER:
   <section style="padding:40px;background:#0a0a0a;color:#666;">
   - Logo, copyright, 4 footer links in a flex row

REQUIRED SCRIPTS before </body>:
<script src="https://cdnjs.cloudflare.com/ajax/libs/gsap/3.12.2/gsap.min.js"></script>
<script src="https://cdnjs.cloudflare.com/ajax/libs/gsap/3.12.2/ScrollTrigger.min.js"></script>
<script src="https://cdnjs.cloudflare.com/ajax/libs/three.js/r128/three.min.js"></script>
<script src="https://unpkg.com/aos@2.3.1/dist/aos.js"></script>

REQUIRED JS in <script> at end:
// AOS
AOS.init({duration:800, once:true});

// GSAP ScrollTrigger
gsap.registerPlugin(ScrollTrigger);
gsap.from('.feature-card', {y:50, opacity:0, duration:0.8, stagger:0.2, scrollTrigger:{trigger:'.features',start:'top 80%'}});

// Three.js hero (particle system matching the theme)
const scene = new THREE.Scene();
const camera = new THREE.PerspectiveCamera(75, window.innerWidth/window.innerHeight, 0.1, 1000);
const renderer = new THREE.WebGLRenderer({canvas: document.getElementById('hero-canvas'), alpha:true, antialias:true});
renderer.setSize(window.innerWidth, window.innerHeight);
renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2));
// [Generate particle system or geometry appropriate for the style preset]
camera.position.z = 5;
function animate() { requestAnimationFrame(animate); /* rotate/animate */ renderer.render(scene, camera); }
animate();
window.addEventListener('resize', () => {
  camera.aspect = window.innerWidth/window.innerHeight;
  camera.updateProjectionMatrix();
  renderer.setSize(window.innerWidth, window.innerHeight);
});

// Mobile nav toggle
const hamburger = document.getElementById('hamburger');
const mobileMenu = document.getElementById('mobile-menu');
if(hamburger) hamburger.addEventListener('click', () => mobileMenu.classList.toggle('open'));

IMAGE RULES:
You have been given N image URLs listed below. You MUST embed every single one using <img src="EXACT_URL"> with explicit width:100%;height:100%;object-fit:cover; styling. Place them as specified in sections above. After writing the HTML do a final check — search for each URL in your output. Missing even one URL means the output is invalid.

STYLE ENFORCEMENT:
Every single element must have explicit CSS. Zero unstyled elements. No default browser styles showing through. This means:
- All text: explicit color (never rely on browser default black)
- All links: color and text-decoration:none explicitly set
- All sections: explicit background color or gradient
- Body: background-color and color set in CSS`

// presetRules maps a style preset name to its detailed design-system rules,
// which are injected into the user prompt.
var presetRules = map[string]string{
	"Glassmorphism": `- Background: deep dark gradient (e.g. #0a0a1a to #1a0a2e) or a vibrant blurred blob background
- All cards and panels: background rgba(255,255,255,0.08), backdrop-filter: blur(20px) saturate(180%), border: 1px solid rgba(255,255,255,0.15), border-radius: 24px
- Text: white or near-white, with subtle text-shadow
- Buttons: glass style with glow on hover (box-shadow with color)
- Hero Three.js: floating translucent geometric shapes (icosahedra, tori) that drift slowly
- Color accents: electric blue #00d4ff, violet #7b2fff
- Everything feels like it's floating behind frosted glass`,

	"Skeuomorphism": `- Background: rich dark leather or wood texture using CSS (repeating gradients simulating grain)
- Cards: look like physical objects — thick inset shadows, embossed borders, felt/leather texture via CSS
- Buttons: look pressable — convex gradient, deep drop shadow, active state pushes in (transform: translateY(2px) + reduced shadow)
- Use warm browns, dark greens, gold (#c9a84c) as accents
- Typography: serif display font (like Playfair Display), feels like a printed document
- Hero Three.js: slowly rotating 3D object that looks metallic/physical (reflective material if possible)
- Every element should feel like you could physically touch it`,

	"Neo Brutalism": `- Background: flat off-white (#f5f0e8) or loud yellow (#ffe600) or hot coral (#ff4d4d)
- All cards: solid thick black border (3-4px), hard offset box-shadow (6px 6px 0px #000), zero border-radius
- Typography: ultra-bold (900 weight), black, compressed/condensed font like 'Bebas Neue' or 'Space Grotesk Black'
- Buttons: same hard shadow treatment, on hover shadow disappears and element shifts (transform: translate(6px,6px))
- Layout: deliberately uneven, asymmetric, overlapping sections
- Hero Three.js: bold wireframe geometry, high contrast, fast rotation
- Colors: maximum 3 flat colors — primary, black, one accent (red/yellow/lime)
- No gradients anywhere. Raw. Brutal. Loud.`,

	"Claymorphism": `- Background: soft pastel gradient (lavender to mint, or peach to sky blue)
- All elements: extremely rounded (border-radius: 32px or more), multi-layer colored drop shadows that give a puffy 3D clay look
  e.g. box-shadow: 0 8px 0 rgba(0,0,0,0.15), 0 16px 40px rgba(pastel-color, 0.4)
- Colors: soft candy palette — #ff9de2 pink, #a8edea mint, #ffd6a5 peach, #b5ead7 sage
- Typography: rounded font like 'Nunito' or 'Baloo 2', friendly and bubbly
- Buttons: inflated/puffy appearance, bounce animation on hover (GSAP elastic ease)
- Hero Three.js: bouncy soft-body-looking blobs using SphereGeometry with vertex noise, pastel colored
- Every element should feel squishy, soft, and toylike
- Lots of emoji and playful micro-interactions`,

	"Minimalism": `- Background: pure white #ffffff or warm off-white #fafaf8
- Typography is EVERYTHING: use one exceptional font (like 'Cormorant Garamond' for serif elegance or 'DM Sans' for modern clean), very large for headlines (clamp(3rem, 8vw, 8rem)), tight tracking on display text
- Color palette: black + white + ONE single accent (pick something unexpected: #ff3000 red, or #0015ff blue, or #00ff87 green)
- No decorative elements. No gradients. No textures. Just type, space, and intentional layout.
- Generous whitespace — sections breathe, nothing is crowded
- Hero Three.js: ultra-minimal — single slowly rotating line or point cloud, very sparse, monochrome
- Animations: very subtle fade-ins and slide-ups only. Nothing flashy.
- Every pixel of spacing is deliberate. This should feel like a luxury brand or art gallery.`,

	"Liquid Glass": `- Background: deep black or very dark navy, with large soft colored light blobs (CSS radial-gradient orbs) positioned around the page
- All surfaces: liquid glass effect — background: rgba(255,255,255,0.05), backdrop-filter: blur(40px) brightness(1.1) saturate(200%), border: 1px solid rgba(255,255,255,0.2), subtle inner glow
- Colors shift and blend like light through glass — use iridescent gradients on text (background-clip: text) in cyan/magenta/gold
- Buttons have a refraction shimmer animation on hover — CSS @keyframes shifting the background-position of a gradient
- Hero Three.js: fluid simulation-like mesh — a PlaneGeometry with animated vertex displacement (sine waves), rendered with a translucent iridescent material
- Typography: modern, clean, light weight — feels like Apple Vision Pro UI
- Everything has a sense of depth, refraction, and light passing through it`,
}

// customThemeRules builds the design rules for a user-supplied custom theme.
func customThemeRules(customTheme string) string {
	return fmt.Sprintf(`CUSTOM THEME — follow the user's exact specifications:
"%s"

Interpret this theme description literally and completely:
- Extract the color palette from the description and define as CSS variables
- Choose fonts that match the mood described
- Apply the aesthetic to every single element — nav, hero, cards, buttons, footer
- If the user mentions specific design movements (Art Deco, Bauhaus, Memphis, etc.) apply them accurately
- The Three.js hero should reflect the theme's mood
- This is their EXACT vision — do not deviate from it`, customTheme)
}

// rulesForPreset returns the design rules for a preset. "Custom" uses the
// user's theme text; unknown names fall back to Minimalism.
func rulesForPreset(preset, customTheme string) string {
	if preset == "Custom" {
		return customThemeRules(customTheme)
	}
	if r, ok := presetRules[preset]; ok {
		return r
	}
	return presetRules["Minimalism"]
}

// customSystemPrompt is a leaner system instruction used for the Custom preset,
// whose user-supplied theme already makes the request long. A shorter system
// prompt cuts latency and reduces the chance of a timeout.
const customSystemPrompt = `You are an expert frontend developer. Generate a complete single-file HTML landing page.

RULES:
1. Return ONLY raw HTML starting with <!DOCTYPE html>. No markdown, no code fences.
2. Include these CDNs: GSAP, Three.js, AOS (CSS+JS), Google Fonts
3. Use the custom theme described by the user — extract colors, fonts, mood, apply everywhere
4. Use ALL provided image URLs as <img src="..."> tags placed in hero, features, and CTA sections
5. 5 sections minimum: Hero (with Three.js canvas), Features (3 cards), Testimonials, Pricing, Footer
6. Fully responsive — mobile breakpoints at 768px, single column layout
7. Real marketing copy — no Lorem ipsum
8. AOS.init() and gsap.registerPlugin(ScrollTrigger) must be called
9. Output must be > 6000 characters`

// GeneratePage creates a brand-new landing page from a user prompt. It uses a
// leaner prompt for Custom mode and automatically retries once with a reduced
// prompt if the first attempt times out.
func GeneratePage(apiKey string, userPrompt string, imageURLs []string, style string, sections []string, customTheme string) (string, error) {
	imagesBlock := "(no images available — generate tasteful CSS-only visuals instead)"
	if len(imageURLs) > 0 {
		imagesBlock = strings.Join(imageURLs, "\n")
	}
	log.Printf("gemini: model=%s style=%q image block in prompt:\n%s", os.Getenv("GEMINI_MODEL"), style, imagesBlock)

	styleRules := rulesForPreset(style, customTheme)

	// Custom mode uses the shorter system prompt.
	systemPrompt := generateSystemPrompt
	if style == "Custom" {
		systemPrompt = customSystemPrompt
	}

	fullUserMsg := fmt.Sprintf(`QUALITY REMINDER — this landing page will be used by a REAL business as their actual website.
The business is: %s
The owner will show this to investors, customers, and partners.

Requirements:
- Write copy as if you are a professional copywriter hired for $10,000
- Every headline should be memorable and punchy (think Stripe: "Financial infrastructure for the internet")
- Feature descriptions should focus on BENEFITS not features ("Save 3 hours per day" not "Has time-saving features")
- Pricing should have realistic prices for the industry
- Testimonials should sound like real humans, with specific details ("Cut our onboarding time by 40%%" not "Great product!")
- The design should make someone say "wow" in the first 3 seconds

Style: %s
%s

Images to embed (ALL %d required — use every URL exactly as written, following the placement map in the system rules):
%s`,
		userPrompt, style, styleRules, len(imageURLs), imagesBlock)

	html, err := callGemini(geminiClient, systemPrompt, fullUserMsg)
	if err == nil || !errors.Is(err, errGeminiTimeout) {
		return html, err
	}

	// Timed out — retry once with a reduced prompt (drop the long style rules
	// block) and a shorter timeout.
	log.Println("gemini: Retrying with reduced prompt...")
	reducedUserMsg := fmt.Sprintf(`Build a landing page for: %s

Style: %s

Images to embed (ALL %d required — use every URL exactly as written):
%s`,
		userPrompt, style, len(imageURLs), imagesBlock)

	return callGemini(geminiRetryClient, systemPrompt, reducedUserMsg)
}

// EditPage applies an instruction to an existing HTML page, using recent
// conversation history for context.
func EditPage(apiKey string, currentHTML string, instruction string, history []session.Message) (string, error) {
	systemPrompt := `You are an expert frontend developer editing an existing HTML page.
The user will give you an instruction. Apply it to the HTML.

STRICT RULES:
- Return ONLY the complete updated HTML. No markdown, no code fences, no explanation.
- Start with <!DOCTYPE html> directly.
- Preserve all existing content unless told to change it.
- Apply the instruction precisely and surgically.`

	// Build a short, chronological summary of recent edit requests for context.
	var historyNote string
	if len(history) > 0 {
		start := 0
		if len(history) > 6 {
			start = len(history) - 6
		}
		var lines []string
		for _, m := range history[start:] {
			if m.Role == "user" {
				lines = append(lines, "- "+m.Content)
			}
		}
		if len(lines) > 0 {
			historyNote = "\n\nEarlier requests in this session (for context):\n" + strings.Join(lines, "\n")
		}
	}

	// A single user turn keeps role ordering valid and avoids resending the
	// full HTML multiple times.
	userMsg := "Here is the current HTML page:\n\n" + currentHTML +
		historyNote +
		"\n\nNow apply this instruction and return the complete updated HTML:\n" + instruction

	return callGemini(geminiClient, systemPrompt, userMsg)
}
