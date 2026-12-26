package extract

import "testing"

func TestBinarySignatureWithoutNUL(t *testing.T) {
	if _, err := NewHTMLExtractor().ExtractResponse(t.Context(), "https://site.test/", []byte("\x89PNG\r\n\x1a\n<html>"), "text/html"); err == nil {
		t.Error("PNG parsed as HTML")
	}
}
