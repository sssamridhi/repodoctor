package report

import (
	"encoding/json"
	"io"

	"github.com/sssamridhi/repodoctor/internal/diag"
)

// WriteJSON renders the report as indented JSON followed by a newline.
func WriteJSON(w io.Writer, r *diag.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}
