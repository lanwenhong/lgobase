package binding

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Bind chooses a decoder from Content-Type and binds path, query, header,
// cookie, form, and JSON values into destination. destination must be a
// non-nil pointer. Validation tags are checked after decoding.
func Bind(request *http.Request, pathValues map[string]string, destination any, config Config) error {
	config = config.normalize()
	if err := validateDestination(destination); err != nil {
		return err
	}
	contentType := ""
	if request != nil {
		contentType, _, _ = mime.ParseMediaType(request.Header.Get("Content-Type"))
	}
	var err error
	switch contentType {
	case "application/json", "text/json":
		err = bindJSON(request, destination, config)
		if err == nil {
			err = bindExternal(request, pathValues, destination, config, true)
		}
	case "application/x-www-form-urlencoded", "multipart/form-data":
		values, valuesErr := formValues(request, config)
		if valuesErr != nil {
			return valuesErr
		}
		err = bindValues(destination, request, pathValues, values, config)
	default:
		err = bindExternal(request, pathValues, destination, config, false)
	}
	if err != nil {
		return err
	}
	return validateBound(destination, config)
}

// BindJSON decodes only a JSON request body and validates the result.
func BindJSON(request *http.Request, destination any, config Config) error {
	config = config.normalize()
	if err := validateDestination(destination); err != nil {
		return err
	}
	if err := bindJSON(request, destination, config); err != nil {
		return err
	}
	return validateBound(destination, config)
}

func validateBound(destination any, config Config) error {
	if config.Validator != nil {
		return config.Validator.Validate(destination)
	}
	return validate(destination)
}

func validateDestination(destination any) error {
	if destination == nil {
		return ErrInvalidDestination
	}
	value := reflect.ValueOf(destination)
	if value.Kind() != reflect.Ptr || value.IsNil() {
		return ErrInvalidDestination
	}
	return nil
}

func bindJSON(request *http.Request, destination any, config Config) error {
	if request == nil || request.Body == nil {
		return ErrEmptyBody
	}
	if request.ContentLength == 0 && request.Body == http.NoBody {
		return ErrEmptyBody
	}
	var limited *bodyLimitReader
	var reader io.Reader = request.Body
	// net/http has already enforced a known Content-Length for server requests.
	// Use the body directly on that common path and reserve the counting wrapper
	// for chunked or otherwise unknown-length readers.
	if request.ContentLength >= 0 {
		if request.ContentLength > config.MaxBodyBytes {
			return ErrBodyTooLarge
		}
	} else {
		limited = &bodyLimitReader{reader: request.Body, limit: config.MaxBodyBytes}
		reader = limited
	}
	decoder := json.NewDecoder(reader)
	if config.DisallowUnknownFields {
		decoder.DisallowUnknownFields()
	}
	err := decoder.Decode(destination)
	// Drain the request before classifying the decode result. This preserves the
	// body-size check precedence of the buffered implementation, including when
	// malformed input is followed by an oversized payload.
	if limited != nil {
		limited.drain()
		if limited.exceeded {
			return ErrBodyTooLarge
		}
	}
	if err != nil {
		if err == io.EOF {
			return ErrEmptyBody
		}
		if err == io.ErrUnexpectedEOF {
			return ErrInvalidJSON
		}
		// Avoid materializing the formatted type and syntax errors just to
		// inspect their text. Unknown-field errors are the one stdlib JSON
		// error represented as an unexported errorString, so only that fallback
		// needs a prefix check.
		switch err.(type) {
		case *json.UnmarshalTypeError, *json.SyntaxError,
			*json.InvalidUnmarshalError, *json.UnsupportedTypeError,
			*json.UnsupportedValueError:
			return ErrInvalidJSON
		}
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return ErrUnknownField
		}
		return ErrInvalidJSON
	}
	// For the normal known-length request, InputOffset reaches Content-Length
	// when the first JSON value consumed the complete body. Avoid a second
	// decoder pass while retaining the trailing-value check for whitespace,
	// additional JSON values, and unknown-length readers.
	if limited == nil && request.ContentLength >= 0 && decoder.InputOffset() == request.ContentLength {
		return nil
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrInvalidJSON
	}
	return nil
}

func bindExternal(request *http.Request, pathValues map[string]string, destination any, config Config, jsonMode bool) error {
	values := sourceValuesFor(request, pathValues, destination, nil, jsonMode)
	return bindValuesWithMode(destination, values, config, jsonMode)
}

type sourceValues struct {
	query         url.Values
	path          map[string]string
	header        url.Values
	cookie        url.Values
	cookieRequest *http.Request
	form          url.Values
}

func bindValues(destination any, request *http.Request, pathValues map[string]string, form url.Values, config Config) error {
	values := sourceValuesFor(request, pathValues, destination, form, false)
	return bindValuesWithMode(destination, values, config, false)
}

func sourceValuesFor(request *http.Request, pathValues map[string]string, destination any, form url.Values, jsonMode bool) sourceValues {
	values := sourceValues{path: pathValues, form: form}
	if request == nil {
		return values
	}
	needQuery, needHeader, needCookie := false, false, false
	for _, field := range metadataFor(reflect.TypeOf(destination)).fields {
		if jsonMode && field.source == "" {
			continue
		}
		switch field.source {
		case "query":
			needQuery = true
		case "header":
			needHeader = true
		case "cookie":
			needCookie = true
		}
	}
	if needQuery {
		values.query = request.URL.Query()
	}
	if needHeader {
		// Header values are read-only during binding. Reusing the request map
		// avoids copying every key and value slice on each request.
		values.header = url.Values(request.Header)
	}
	if needCookie {
		// Resolve cookie fields lazily. Request.CookiesNamed avoids building a map and
		// parsing unrelated cookies when a destination has only one cookie field.
		values.cookieRequest = request
	}
	return values
}

func bindValuesWithMode(destination any, values sourceValues, config Config, jsonMode bool) error {
	value := reflect.ValueOf(destination).Elem()
	metadata := metadataFor(value.Type())
	var fieldErrors Errors
	for _, field := range metadata.fields {
		if jsonMode && field.source == "" {
			continue
		}
		items, ok := values.get(field.source, field.sourceName)
		if !ok || len(items) == 0 {
			continue
		}
		destinationField, valid := fieldByIndex(value, field.index, true)
		if !valid || !destinationField.CanSet() {
			continue
		}
		if err := setValue(destinationField, items, config); err != nil {
			if fieldErrors == nil {
				fieldErrors = newFieldErrors(len(metadata.fields))
			}
			appendError(&fieldErrors, field.name, "type", "invalid field value")
		}
	}
	if len(fieldErrors) > 0 {
		return fieldErrors
	}
	return nil
}

func (v sourceValues) get(source, name string) ([]string, bool) {
	if source == "" {
		return nil, false
	}
	if source == "path" {
		value, ok := v.path[name]
		if !ok {
			return nil, false
		}
		return []string{value}, true
	}
	var values url.Values
	switch source {
	case "query":
		values = v.query
	case "header":
		values = v.header
	case "cookie":
		if v.cookieRequest != nil {
			cookies := v.cookieRequest.CookiesNamed(name)
			if len(cookies) == 0 {
				return nil, false
			}
			if len(cookies) == 1 {
				return []string{cookies[0].Value}, true
			}
			items := make([]string, len(cookies))
			for index, cookie := range cookies {
				items[index] = cookie.Value
			}
			return items, true
		}
		values = v.cookie
	case "form":
		values = v.form
	default:
		return nil, false
	}
	items, ok := values[name]
	if !ok {
		// HTTP header names are case insensitive.
		for key, candidate := range values {
			if strings.EqualFold(key, name) {
				return candidate, true
			}
		}
	}
	return items, ok
}

func setValue(destination reflect.Value, items []string, config Config) error {
	if destination.Kind() == reflect.Ptr {
		if destination.IsNil() {
			destination.Set(reflect.New(destination.Type().Elem()))
		}
		return setValue(destination.Elem(), items, config)
	}
	if destination.Type() == reflect.TypeOf(time.Time{}) {
		parsed, err := parseTime(items[0], config)
		if err != nil {
			return err
		}
		destination.Set(reflect.ValueOf(parsed))
		return nil
	}
	if destination.Type() == reflect.TypeOf(time.Duration(0)) {
		parsed, err := time.ParseDuration(items[0])
		if err != nil {
			return err
		}
		destination.SetInt(int64(parsed))
		return nil
	}
	if destination.CanAddr() {
		if unmarshaler, ok := destination.Addr().Interface().(encoding.TextUnmarshaler); ok {
			return unmarshaler.UnmarshalText([]byte(items[0]))
		}
	}
	switch destination.Kind() {
	case reflect.String:
		destination.SetString(items[0])
	case reflect.Bool:
		parsed, err := strconv.ParseBool(items[0])
		if err != nil {
			return err
		}
		destination.SetBool(parsed)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		parsed, err := strconv.ParseInt(items[0], 10, destination.Type().Bits())
		if err != nil {
			return err
		}
		destination.SetInt(parsed)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		parsed, err := strconv.ParseUint(items[0], 10, destination.Type().Bits())
		if err != nil {
			return err
		}
		destination.SetUint(parsed)
	case reflect.Float32, reflect.Float64:
		parsed, err := strconv.ParseFloat(items[0], destination.Type().Bits())
		if err != nil {
			return err
		}
		destination.SetFloat(parsed)
	case reflect.Slice:
		if destination.Type().Elem().Kind() == reflect.Uint8 {
			destination.SetBytes([]byte(items[0]))
			return nil
		}
		if destination.Type().Elem().Kind() == reflect.String {
			values := reflect.ValueOf(items)
			if values.Type() == destination.Type() {
				destination.Set(values)
				return nil
			}
			if values.Type().ConvertibleTo(destination.Type()) {
				destination.Set(values.Convert(destination.Type()))
				return nil
			}
		}
		result := reflect.MakeSlice(destination.Type(), len(items), len(items))
		for index, item := range items {
			if err := setValue(result.Index(index), []string{item}, config); err != nil {
				return err
			}
		}
		destination.Set(result)
	case reflect.Array:
		if len(items) != destination.Len() {
			return fmt.Errorf("array length mismatch")
		}
		for index, item := range items {
			if err := setValue(destination.Index(index), []string{item}, config); err != nil {
				return err
			}
		}
	default:
		return ErrInvalidValue
	}
	return nil
}

func parseTime(value string, config Config) (time.Time, error) {
	var last error
	for _, layout := range parseTimeLayouts(config) {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed, nil
		}
		last = err
	}
	return time.Time{}, last
}

func readBody(reader io.Reader, maxBytes int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, ErrInvalidValue
	}
	if int64(len(body)) > maxBytes {
		return nil, ErrBodyTooLarge
	}
	return body, nil
}

// bodyLimitReader bounds a streaming JSON decode without allocating a second
// copy of the request body. It reads at most limit+1 bytes so callers can
// distinguish an exactly-at-limit body from an oversized one.
type bodyLimitReader struct {
	reader   io.Reader
	limit    int64
	read     int64
	exceeded bool
}

func (r *bodyLimitReader) Read(p []byte) (int, error) {
	remaining := r.limit + 1 - r.read
	if remaining <= 0 {
		r.exceeded = true
		return 0, io.EOF
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := r.reader.Read(p)
	r.read += int64(n)
	if r.read > r.limit {
		r.exceeded = true
	}
	return n, err
}

func (r *bodyLimitReader) drain() {
	var scratch [512]byte
	for !r.exceeded {
		n, err := r.Read(scratch[:])
		if n == 0 || err != nil {
			return
		}
	}
}

func formValues(request *http.Request, config Config) (url.Values, error) {
	if request == nil {
		return make(url.Values), nil
	}
	values := request.URL.Query()
	if request.Body == nil {
		return values, nil
	}
	contentType, params, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if contentType == "multipart/form-data" && request.MultipartForm != nil {
		mergeValues(values, request.MultipartForm.Value)
		return values, nil
	}
	body, err := readBody(request.Body, config.MaxBodyBytes)
	if err != nil {
		return nil, err
	}
	if err != nil {
		return nil, ErrInvalidValue
	}
	switch contentType {
	case "application/x-www-form-urlencoded":
		bodyValues, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, ErrInvalidValue
		}
		mergeValues(values, bodyValues)
	case "multipart/form-data":
		boundary := params["boundary"]
		if boundary == "" {
			return nil, ErrInvalidValue
		}
		reader := multipart.NewReader(bytes.NewReader(body), boundary)
		for {
			part, nextErr := reader.NextPart()
			if nextErr == io.EOF {
				break
			}
			if nextErr != nil {
				return nil, ErrInvalidValue
			}
			if part.FileName() != "" {
				continue
			}
			value, readErr := io.ReadAll(io.LimitReader(part, config.MaxBodyBytes+1))
			part.Close()
			if readErr != nil || int64(len(value)) > config.MaxBodyBytes {
				return nil, ErrBodyTooLarge
			}
			values.Add(part.FormName(), string(value))
		}
	}
	return values, nil
}

func mergeValues(destination, source url.Values) {
	for key, values := range source {
		for _, value := range values {
			destination.Add(key, value)
		}
	}
}
