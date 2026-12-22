package mailaroo

// Compile Markdown documentation and build the search index
//go:generate go run ./cmd/docsgen -src ./docs -out ./internal/docs/embedded/docs_index.json

// Generate Templ components
//go:generate templ generate

// Build Tailwind CSS (v4 uses CSS-first configuration in static/css/input.css)
//go:generate tailwindcss -i ./static/css/input.css -o ./static/css/output.css --minify
