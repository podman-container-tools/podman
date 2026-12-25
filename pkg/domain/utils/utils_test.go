package utils

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

func TestToLibpodFilters(t *testing.T) {
	good := url.Values{}
	good.Set("apple", "red")
	good.Set("banana", "yellow")
	good.Set("pear", "")
	goodResult := []string{"apple=red", "banana=yellow", "pear="}

	empty := url.Values{}
	type args struct {
		f url.Values
	}
	tests := []struct {
		name        string
		args        args
		wantFilters []string
	}{
		{
			name: "GoodURLValue",
			args: args{
				f: good,
			},
			wantFilters: goodResult,
		},
		{
			name: "RepeatedFilters",
			args: args{
				f: url.Values{"label": {"a", "version=1.0"}, "label!": {"keep1", "keep2"}},
			},
			wantFilters: []string{"label=a", "label=version=1.0", "label!=keep1", "label!=keep2"},
		},
		{
			name: "EmptyValueList",
			args: args{
				f: url.Values{"label": {}, "label!": {""}},
			},
			wantFilters: []string{"label!="},
		},
		{
			name: "Nil",
			args: args{
				f: nil,
			},
			wantFilters: nil,
		},
		{
			name: "Empty",
			args: args{
				f: empty,
			},
			wantFilters: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.ElementsMatch(t, tt.wantFilters, ToLibpodFilters(tt.args.f))
		})
	}
}

func TestToLibpodFiltersValueOrder(t *testing.T) {
	filters := url.Values{"label": {"b", "a", "b", "c"}}
	assert.Equal(t, []string{"label=b", "label=a", "label=b", "label=c"}, ToLibpodFilters(filters))
}

func TestToURLValues(t *testing.T) {
	good := url.Values{}
	good.Set("apple", "red")
	good.Set("banana", "yellow")
	good.Set("pear", "")
	goodResult := []string{"apple=red", "banana=yellow", "pear="}

	type args struct {
		f []string
	}
	tests := []struct {
		name        string
		args        args
		wantFilters url.Values
	}{
		{
			name:        "Nil",
			args:        args{nil},
			wantFilters: url.Values{},
		},
		{
			name:        "Empty",
			args:        args{[]string{}},
			wantFilters: url.Values{},
		},
		{
			name:        "Good",
			args:        args{goodResult},
			wantFilters: good,
		},
		{
			name: "RepeatedFilters",
			args: args{[]string{"label=a", "label!=keep", "label=version=1.0", "label=a", "label=z"}},
			wantFilters: url.Values{
				"label":  {"a", "version=1.0", "a", "z"},
				"label!": {"keep"},
			},
		},
		{
			name:        "MissingAndEmptyValues",
			args:        args{[]string{"dangling", "label=", "", "=val"}},
			wantFilters: url.Values{"dangling": {""}, "label": {""}, "": {"", "val"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantFilters, ToURLValues(tt.args.f))
		})
	}
}

func TestParseSCPArgs(t *testing.T) {
	args := []string{"alpine", "root@localhost::"}
	var source *entities.ScpTransferImageOptions
	var dest *entities.ScpTransferImageOptions
	var err error
	source, _, err = ParseImageSCPArg(args[0])
	assert.NoError(t, err)
	assert.Equal(t, source.Image, "alpine")

	dest, _, err = ParseImageSCPArg(args[1])
	assert.NoError(t, err)
	assert.Equal(t, dest.Image, "")
	assert.Equal(t, dest.User, "root")

	args = []string{"root@localhost::alpine"}
	source, _, err = ParseImageSCPArg(args[0])
	assert.NoError(t, err)
	assert.Equal(t, source.User, "root")
	assert.Equal(t, source.Image, "alpine")

	args = []string{"charliedoern@192.168.68.126::alpine", "foobar@192.168.68.126::"}
	source, _, err = ParseImageSCPArg(args[0])
	assert.NoError(t, err)
	assert.True(t, source.Remote)
	assert.Equal(t, source.Image, "alpine")

	dest, _, err = ParseImageSCPArg(args[1])
	assert.NoError(t, err)
	assert.True(t, dest.Remote)
	assert.Equal(t, dest.Image, "")

	args = []string{"charliedoern@192.168.68.126::alpine"}
	source, _, err = ParseImageSCPArg(args[0])
	assert.NoError(t, err)
	assert.True(t, source.Remote)
	assert.Equal(t, source.Image, "alpine")
}
