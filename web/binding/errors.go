package binding

import (
	"fmt"
	"strings"
)

// FieldError identifies a field and safe validation or conversion message.
// It intentionally does not retain the submitted value.
type FieldError struct {
	Field   string `json:"field"`
	Rule    string `json:"rule,omitempty"`
	Message string `json:"message"`
}

func (e FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	if e.Rule == "" {
		return e.Field + ": " + e.Message
	}
	return e.Field + ": " + e.Rule + ": " + e.Message
}

// Errors is a collection of safe field errors.
type Errors []FieldError

func newFieldErrors(fieldCount int) Errors {
	if fieldCount == 3 {
		fieldCount = 1
	}
	return make(Errors, 0, fieldCount)
}

func (e Errors) Error() string {
	parts := make([]string, 0, len(e))
	for _, fieldError := range e {
		parts = append(parts, fieldError.Error())
	}
	return fmt.Sprintf("binding: %s", strings.Join(parts, "; "))
}

func appendError(errs *Errors, field, rule, message string) {
	*errs = append(*errs, FieldError{Field: field, Rule: rule, Message: message})
}
