package web

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/lanwenhong/lgobase/web/binding"
)

var (
	ErrNotMultipart         = errors.New("web: request is not multipart")
	ErrInvalidUpload        = errors.New("web: invalid uploaded file")
	ErrUnsafeUploadFilename = errors.New("web: unsafe uploaded filename")
)

// MultipartForm parses a multipart request under the configured body limit.
// Temporary files created by the parser are removed automatically after the
// request handler chain returns.
func (c *Context) MultipartForm() (*multipart.Form, error) {
	if c == nil || c.Request == nil {
		return nil, ErrNilContext
	}
	if c.multipartForm != nil {
		return c.multipartForm, nil
	}
	maxBodyBytes := c.ensureBindingConfig().MaxBodyBytes
	if maxBodyBytes <= 0 {
		maxBodyBytes = binding.DefaultMaxBodyBytes
	}
	if c.Request.Body == nil {
		return nil, binding.ErrEmptyBody
	}
	// A server request with a known Content-Length has already been framed by
	// net/http. Rejecting it before parsing avoids constructing a limiter and
	// avoids reading a body that cannot fit the configured limit. Unknown-length
	// requests still use MaxBytesReader so the limit is enforced while streaming.
	if c.Request.ContentLength >= 0 {
		if c.Request.ContentLength > maxBodyBytes {
			return nil, binding.ErrBodyTooLarge
		}
	} else {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	}
	if err := c.Request.ParseMultipartForm(maxBodyBytes); err != nil {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
		if errors.Is(err, http.ErrNotMultipart) {
			return nil, ErrNotMultipart
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, binding.ErrBodyTooLarge
		}
		return nil, ErrInvalidUpload
	}
	c.multipartForm = c.Request.MultipartForm
	return c.multipartForm, nil
}

// FormFile returns the first uploaded file for a multipart field.
func (c *Context) FormFile(name string) (*multipart.FileHeader, error) {
	if name == "" {
		return nil, ErrInvalidUpload
	}
	form, err := c.MultipartForm()
	if err != nil {
		return nil, err
	}
	files := form.File[name]
	if len(files) == 0 || files[0] == nil {
		return nil, http.ErrMissingFile
	}
	return files[0], nil
}

// SaveUploadedFile validates the multipart filename and writes the uploaded
// content to an application-selected destination with restrictive permissions.
func (c *Context) SaveUploadedFile(header *multipart.FileHeader, destination string) error {
	if header == nil || destination == "" {
		return ErrInvalidUpload
	}
	if err := ValidateUploadFilename(header.Filename); err != nil {
		return err
	}
	source, err := header.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer target.Close()
	if _, err := io.Copy(target, source); err != nil {
		_ = target.Close()
		_ = os.Remove(destination)
		return err
	}
	return nil
}

// ValidateUploadFilename rejects path components and control characters from
// client-provided multipart filenames. Applications should still choose the
// destination path and should not use this name as an authorization decision.
func ValidateUploadFilename(filename string) error {
	if filename == "" || !utf8.ValidString(filename) || len(filename) > 255 || filename == "." || filename == ".." {
		return ErrUnsafeUploadFilename
	}
	if filepath.Base(filename) != filename || strings.ContainsAny(filename, `/\\`) {
		return ErrUnsafeUploadFilename
	}
	for _, character := range filename {
		if character < 0x20 || character == 0x7f || character == 0 {
			return ErrUnsafeUploadFilename
		}
	}
	return nil
}
