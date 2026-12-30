package utils

import (
	"fmt"
	"net/url"
	"strings"

	jsoniter "github.com/json-iterator/go"
)

var json = jsoniter.ConfigCompatibleWithStandardLibrary

// DeepCopy does a deep copy of a structure
// Error checking of parameters delegated to json engine
var DeepCopy = func(dst any, src any) error {
	payload, err := json.Marshal(src)
	if err != nil {
		return err
	}

	err = json.Unmarshal(payload, dst)
	if err != nil {
		return err
	}
	return nil
}

// ToLibpodFilters returns one key=value filter per value, skipping empty value slices
// and preserving the order of values for each key.
func ToLibpodFilters(f url.Values) (filters []string) {
	var count int
	for _, values := range f {
		count += len(values)
	}
	if count == 0 {
		return nil
	}
	filters = make([]string, 0, count)
	for key, values := range f {
		for _, value := range values {
			filters = append(filters, key+"="+value)
		}
	}
	return filters
}

// ToURLValues splits filters at the first '=' and treats a missing value as an empty string.
func ToURLValues(f []string) (filters url.Values) {
	filters = make(url.Values, len(f))
	for _, v := range f {
		key, val, _ := strings.Cut(v, "=")
		filters.Add(key, val)
	}
	return filters
}

// ParseAnnotations takes a string slice of options, expected to be "key=val" and returns
// a string map where the map index is the key and points to the value
func ParseAnnotations(options []string) (map[string]string, error) {
	annotations := make(map[string]string)
	for _, annotationSpec := range options {
		key, val, hasVal := strings.Cut(annotationSpec, "=")
		if !hasVal {
			return nil, fmt.Errorf("no value given for annotation %q", key)
		}
		annotations[key] = val
	}
	return annotations, nil
}
