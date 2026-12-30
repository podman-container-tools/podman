package image

import (
	"context"

	"go.podman.io/image/v5/internal/digests"
	"go.podman.io/image/v5/internal/imagedestination"
	"go.podman.io/image/v5/internal/private"
	"go.podman.io/image/v5/pkg/blobinfocache/none"
	"go.podman.io/image/v5/types"
)

// commonImage shares code implementing some parts of types.Image
// for implementations of genericManifest.
type commonImage struct {
	genericManifest // Embedded anonymously, so that an anonymous embedding of commonImage exposes the genericManifest methods as well.
}

// EditedImage returns an EditableImage modified according to edits.
// Everything in info should be provided, other fields should be set only if a modification is desired.
// This does not change the state of the original Image object.
// The returned error will be a manifest.ManifestLayerCompressionIncompatibilityError if
// manifests of type edits.ManifestMIMEType can not include layers that are compressed
// in accordance with the CompressionOperation and CompressionAlgorithm specified in one
// or more edits.LayerInfos items, though retrying with a different
// edits.ManifestMIMEType or with different CompressionOperation+CompressionAlgorithm
// values might succeed.
func (i *commonImage) EditedImage(ctx context.Context, edits EditedImageEdits, info EditedImageInfo) (EditableImage, error) {
	m, err := i.genericManifest.editedImage(ctx, edits, info)
	if err != nil {
		return nil, err
	}
	return memoryImageFromManifest(m), nil
}

// UpdatedImageNeedsLayerDiffIDs returns true iff UpdatedImage(options) needs InformationOnly.LayerDiffIDs.
// This is a horribly specific interface, but computing InformationOnly.LayerDiffIDs can be very expensive to compute
// (most importantly it forces us to download the full layers even if they are already present at the destination).
func (i *commonImage) UpdatedImageNeedsLayerDiffIDs(options types.ManifestUpdateOptions) bool {
	return i.genericManifest.EditedImageNeedsLayerDiffIDs(editedImageEditsFromManifestUpdateOptions(&options))
}

// UpdatedImage returns a types.Image modified according to options.
// Everything in options.InformationOnly should be provided, other fields should be set only if a modification is desired.
// This does not change the state of the original Image object.
// The returned error will be a manifest.ManifestLayerCompressionIncompatibilityError if
// manifests of type options.ManifestMIMEType can not include layers that are compressed
// in accordance with the CompressionOperation and CompressionAlgorithm specified in one
// or more options.LayerInfos items, though retrying with a different
// options.ManifestMIMEType or with different CompressionOperation+CompressionAlgorithm
// values might succeed.
func (i *commonImage) UpdatedImage(ctx context.Context, options types.ManifestUpdateOptions) (types.Image, error) {
	// Callers are, as documented above, required to provide everything in options.InformationOnly,
	// but various callers that don’t convert to schema1 don’t do that… they would need to define
	// (or c/image would need to provide) an always-failing ImageDestination to call this correctly.
	// Instead (for now?) silently accept options.InformationOnly.Destination == nil, without crashing
	// in FromPublic (and crash if the editedImage implementation ever needs to use the destination,
	// just like previous versions would).
	var destination private.ImageDestination
	if options.InformationOnly.Destination != nil {
		destination = imagedestination.FromPublic(options.InformationOnly.Destination)
	}
	m, err := i.genericManifest.editedImage(ctx,
		editedImageEditsFromManifestUpdateOptions(&options),
		EditedImageInfo{
			Destination: destination,
			Cache:       none.NoCache,
			Digests:     digests.CanonicalDefault(),

			LayerInfos:   options.InformationOnly.LayerInfos,
			LayerDiffIDs: options.InformationOnly.LayerDiffIDs,
		})
	if err != nil {
		return nil, err
	}
	return memoryImageFromManifest(m), nil
}

// editedImageEditsFromManifestUpdateOptions returns EditedImageEdits corresponding to types.ManifestUpdateOptions.
func editedImageEditsFromManifestUpdateOptions(options *types.ManifestUpdateOptions) EditedImageEdits {
	return EditedImageEdits{
		LayerInfos:              options.LayerInfos,
		EmbeddedDockerReference: options.EmbeddedDockerReference,
		ManifestMIMEType:        options.ManifestMIMEType,
	}
}
