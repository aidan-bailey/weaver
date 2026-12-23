package handler

// Request body caps, applied by middleware.BodyLimit (every route) and
// middleware.MaxBodySize (upload routes) in api/cmd/server/router.go.
const (
	// DefaultMaxBodySize caps every request body unless its route raises it.
	DefaultMaxBodySize = 1 << 20

	// MultipartOverhead allows for a multipart body's boundaries, part
	// headers and other fields beyond its file.
	MultipartOverhead = 1 << 20

	// avatarMaxFileSize is the largest avatar image UploadAvatar accepts.
	avatarMaxFileSize = 2 << 20

	// AvatarMaxBodySize caps the avatar upload route's body.
	AvatarMaxBodySize = avatarMaxFileSize + MultipartOverhead
)

// UploadMaxBodySize is the body cap for an upload route whose largest file
// is maxFile bytes.
func UploadMaxBodySize(maxFile int64) int64 {
	return maxFile + MultipartOverhead
}
