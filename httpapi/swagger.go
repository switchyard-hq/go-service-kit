package httpapi

import (
	"html/template"
	"net/http"
)

// swaggerPage is Swagger UI pointed at /openapi.yaml. Its scripts come from a
// pinned major version on unpkg; the page holds no data of its own.
const swaggerPage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>{{.}}</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js" crossorigin></script>
  <script>
    window.onload = () => { window.ui = SwaggerUIBundle({ url: "/openapi.yaml", dom_id: "#swagger-ui" }); };
  </script>
</body>
</html>
`

// WriteSwaggerUI answers with Swagger UI for the description the service
// serves at /openapi.yaml.
func WriteSwaggerUI(w http.ResponseWriter, title string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = template.Must(template.New("swagger").Parse(swaggerPage)).Execute(w, title) // fails only if the client left
}
