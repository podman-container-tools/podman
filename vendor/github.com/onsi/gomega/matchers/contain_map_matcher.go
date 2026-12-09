package matchers

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/onsi/gomega/format"
	"github.com/onsi/gomega/matchers/internal/miter"
)

// ContainMapMatcher checks every expected entry as HaveKeyWithValue would.  It keeps no
// state between Match and FailureMessage, so Expected is its only field and it formats
// cleanly when nested inside another matcher's output.
type ContainMapMatcher struct {
	Expected any
}

type containMapFailure struct {
	key     any
	sortKey string
	missing bool
	message string
	err     error

	// for a matcher key, the actual key whose value was compared
	actualKey    any
	hasActualKey bool
}

var containMapAddress = regexp.MustCompile(`0x[0-9a-f]+`)

type containMapEntry struct {
	key, value reflect.Value
}

func (matcher *ContainMapMatcher) Match(actual any) (success bool, err error) {
	failures, err := matcher.evaluate(actual, false)
	if err != nil {
		return false, err
	}
	return len(failures) == 0, nil
}

func (matcher *ContainMapMatcher) FailureMessage(actual any) (message string) {
	message = format.Message(actual, "to contain map", matcher.Expected)
	failures, err := matcher.evaluate(actual, true)
	if err != nil {
		return message + "\n" + err.Error()
	}

	var missing []any
	var mismatched []string
	for _, failure := range failures {
		if failure.missing {
			missing = append(missing, failure.key)
		} else {
			message := failure.message
			if failure.hasActualKey {
				message = "for key\n" + format.Object(failure.actualKey, 1) + "\n" + message
			}
			mismatched = append(mismatched, format.Object(failure.key, 1)+"\n"+format.IndentString(message, 2))
		}
	}
	if len(missing) > 0 {
		message += "\nthe missing keys were\n" + format.Object(missing, 1)
	}
	if len(mismatched) > 0 {
		message += "\nthe mismatched values were\n" + strings.Join(mismatched, "\n")
	}
	return message
}

func (matcher *ContainMapMatcher) NegatedFailureMessage(actual any) (message string) {
	return format.Message(actual, "not to contain map", matcher.Expected)
}

// evaluate returns the failing entries sorted by key.  A matcher error is returned in
// place of the failures, for the first entry (by key) that has one.
func (matcher *ContainMapMatcher) evaluate(actual any, withMessages bool) ([]*containMapFailure, error) {
	if !isMap(actual) && !miter.IsSeq2(actual) {
		return nil, fmt.Errorf("ContainMap matcher expects a map/iter.Seq2.  Got:\n%s", format.Object(actual, 1))
	}
	if !isMap(matcher.Expected) && !miter.IsSeq2(matcher.Expected) {
		return nil, fmt.Errorf("ContainMap matcher expects the expected value to be a map/iter.Seq2.  Got:\n%s", format.Object(matcher.Expected, 1))
	}

	var failures []*containMapFailure
	entries := collectMapEntries(matcher.Expected)
	// an iter.Seq2 is run once, however many expected entries must scan it
	eachActual := func(yield func(k, v reflect.Value) bool) { eachMapEntry(actual, yield) }
	if miter.IsSeq2(actual) {
		actualEntries := collectMapEntries(actual)
		eachActual = func(yield func(k, v reflect.Value) bool) {
			for _, entry := range actualEntries {
				if !yield(entry.key, entry.value) {
					return
				}
			}
		}
	}
	for _, entry := range entries {
		if failure := containMapEntryFailure(actual, eachActual, entry.key.Interface(), entry.value.Interface(), withMessages); failure != nil {
			failures = append(failures, failure)
		}
	}

	hasError := slices.ContainsFunc(failures, func(f *containMapFailure) bool { return f.err != nil })
	if withMessages || hasError {
		for _, failure := range failures {
			// addresses are stripped so matcher keys sort by content rather than by where they were allocated
			failure.sortKey = containMapAddress.ReplaceAllString(format.Object(failure.key, 1), "0x")
		}
		slices.SortStableFunc(failures, func(a, b *containMapFailure) int { return strings.Compare(a.sortKey, b.sortKey) })
	}
	if hasError {
		return nil, failures[slices.IndexFunc(failures, func(f *containMapFailure) bool { return f.err != nil })].err
	}
	return failures, nil
}

// containMapEntryFailure returns nil if actual has an entry matching key and value, exactly
// as HaveKeyWithValue(key, value) would decide; otherwise it says why not.
func containMapEntryFailure(actual any, eachActual func(yield func(k, v reflect.Value) bool), key, value any, withMessage bool) *containMapFailure {
	keyMatcher, keyIsMatcher := key.(omegaMatcher)
	if !keyIsMatcher {
		keyMatcher = &EqualMatcher{Expected: key}
	}
	valueMatcher, valueIsMatcher := value.(omegaMatcher)
	if !valueIsMatcher {
		valueMatcher = &EqualMatcher{Expected: value}
	}

	var keyErr error
	var valueMismatches []containMapEntry
	var valueErrs []containMapEntry
	var valueErrMessages []error
	valueMatches := func(k, v reflect.Value) bool {
		success, err := valueMatcher.Match(v.Interface())
		switch {
		case err != nil:
			valueErrs = append(valueErrs, containMapEntry{k, v})
			valueErrMessages = append(valueErrMessages, err)
		case !success:
			valueMismatches = append(valueMismatches, containMapEntry{k, v})
		}
		return err == nil && success
	}

	matched := false
	if v, found, decided := containMapLookup(actual, key, keyIsMatcher); decided {
		if found {
			matched = valueMatches(reflect.ValueOf(key), v)
		}
	} else {
		eachActual(func(k, v reflect.Value) bool {
			success, err := keyMatcher.Match(k.Interface())
			if err != nil {
				if keyErr == nil || err.Error() < keyErr.Error() {
					keyErr = err
				}
				return true
			}
			if success {
				matched = valueMatches(k, v)
			}
			return !matched
		})
	}
	if matched {
		return nil
	}

	switch {
	case len(valueErrs) > 0:
		i := firstByKey(valueErrs)
		return &containMapFailure{key: key, err: fmt.Errorf("ContainMap's value matcher for key\n%s\nfailed with:\n%s%s", format.Object(valueErrs[i].key.Interface(), 1), format.Indent, valueErrMessages[i].Error())}
	case keyErr != nil:
		return &containMapFailure{key: key, err: fmt.Errorf("ContainMap's key matcher for expected key\n%s\nfailed with:\n%s%s", format.Object(key, 1), format.Indent, keyErr.Error())}
	case len(valueMismatches) > 0:
		failure := &containMapFailure{key: key}
		if withMessage {
			mismatch := valueMismatches[firstByKey(valueMismatches)]
			failure.actualKey, failure.hasActualKey = mismatch.key.Interface(), keyIsMatcher
			_, _ = valueMatcher.Match(mismatch.value.Interface())
			failure.message = valueMatcher.FailureMessage(mismatch.value.Interface())
		}
		return failure
	default:
		return &containMapFailure{key: key, missing: true}
	}
}

// firstByKey returns the index of the entry with the smallest formatted key, so that
// reports do not depend on map iteration order.
func firstByKey(entries []containMapEntry) int {
	best, bestKey := 0, ""
	for i, entry := range entries {
		if key := format.Object(entry.key.Interface(), 1); i == 0 || key < bestKey {
			best, bestKey = i, key
		}
	}
	return best
}

// containMapLookup avoids scanning a map for a plain key when a direct lookup is
// conclusive.  decided is false when the caller must scan.
func containMapLookup(actual any, key any, keyIsMatcher bool) (value reflect.Value, found, decided bool) {
	if keyIsMatcher || key == nil || !isMap(actual) {
		return reflect.Value{}, false, false
	}
	m, k := reflect.ValueOf(actual), reflect.ValueOf(key)
	if !equalAgreesWithDeepEqual(k.Type()) {
		return reflect.Value{}, false, false
	}
	// Equal only matches identical types; a concrete key type must not be satisfied by an assignable one.
	keyType := m.Type().Key()
	if (keyType.Kind() == reflect.Interface && !k.Type().Implements(keyType)) || (keyType.Kind() != reflect.Interface && k.Type() != keyType) {
		return reflect.Value{}, false, true
	}
	value = m.MapIndex(k)
	return value, value.IsValid(), true
}

// equalAgreesWithDeepEqual reports whether two values of type t are DeepEqual (which is
// what Equal uses) exactly when they are ==, so a failed lookup proves there is no match.
// Pointers, interfaces and the like can be DeepEqual without being ==.
func equalAgreesWithDeepEqual(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String:
		return true
	case reflect.Array:
		return equalAgreesWithDeepEqual(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			// == and map hashing skip blank fields; DeepEqual compares them
			if t.Field(i).Name == "_" || !equalAgreesWithDeepEqual(t.Field(i).Type) {
				return false
			}
		}
		return true
	}
	return false
}

func collectMapEntries(mapOrSeq2 any) []containMapEntry {
	var entries []containMapEntry
	eachMapEntry(mapOrSeq2, func(k, v reflect.Value) bool {
		entries = append(entries, containMapEntry{k, v})
		return true
	})
	return entries
}

func eachMapEntry(mapOrSeq2 any, yield func(k, v reflect.Value) bool) {
	if miter.IsSeq2(mapOrSeq2) {
		miter.IterateKV(mapOrSeq2, yield)
		return
	}
	for iter := reflect.ValueOf(mapOrSeq2).MapRange(); iter.Next(); {
		if !yield(iter.Key(), iter.Value()) {
			return
		}
	}
}
