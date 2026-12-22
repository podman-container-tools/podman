package matchers

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/onsi/gomega/format"
)

var errorType = reflect.TypeOf((*error)(nil)).Elem()

type BeAssignableToErrorMatcher struct {
	Target any
}

func (matcher *BeAssignableToErrorMatcher) Match(actual any) (success bool, err error) {
	// errors.As panics on a bad target, so check it up front and return an error instead.
	if !isValidAsTarget(matcher.Target) {
		return false, fmt.Errorf("BeAssignableToError expects a non-nil pointer to a type implementing error or to an interface, got:\n%s", format.Object(matcher.Target, 1))
	}

	if isNil(actual) {
		return false, fmt.Errorf("Expected an error, got nil")
	}

	if !isError(actual) {
		return false, fmt.Errorf("Expected an error.  Got:\n%s", format.Object(actual, 1))
	}

	return errors.As(actual.(error), matcher.Target), nil
}

func isValidAsTarget(target any) bool {
	if target == nil {
		return false
	}
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return false
	}
	elem := v.Type().Elem()
	return elem.Kind() == reflect.Interface || elem.Implements(errorType)
}

func (matcher *BeAssignableToErrorMatcher) FailureMessage(actual any) (message string) {
	return format.Message(actual, "to have an error in its chain assignable to "+matcher.targetTypeName())
}

func (matcher *BeAssignableToErrorMatcher) NegatedFailureMessage(actual any) (message string) {
	return format.Message(actual, "not to have an error in its chain assignable to "+matcher.targetTypeName())
}

func (matcher *BeAssignableToErrorMatcher) targetTypeName() string {
	return reflect.TypeOf(matcher.Target).Elem().String()
}
