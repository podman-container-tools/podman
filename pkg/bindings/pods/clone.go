package pods

import (
	"bytes"
	"context"
	"net/http"

	jsoniter "github.com/json-iterator/go"
	"go.podman.io/podman/v6/pkg/bindings"
	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

// Clone creates a copy of the given pod and its containers. Options that are
// not set keep the value of the original pod.
func Clone(ctx context.Context, nameOrID string, options *CloneOptions) (*types.PodCloneReport, error) {
	if options == nil {
		options = new(CloneOptions)
	}
	conn, err := bindings.GetClient(ctx)
	if err != nil {
		return nil, err
	}
	body, err := jsoniter.Marshal(options)
	if err != nil {
		return nil, err
	}
	response, err := conn.DoRequest(ctx, bytes.NewReader(body), http.MethodPost, "/pods/%s/clone", nil, nil, nameOrID)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	var report types.PodCloneReport
	if err := response.Process(&report); err != nil {
		return nil, err
	}
	return &report, nil
}
