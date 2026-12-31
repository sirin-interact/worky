package agentview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	// MaxPictures is how many of a step a client is told of.
	MaxPictures = 50
	// maxPicture is the most that is written to a file for a client.
	maxPicture = 64 << 20
)

// Pictured is a source whose steps can have pictures.
type Pictured interface {
	// Picture returns the one that a ref in a step names.
	Picture(ctx context.Context, ref string) (Picture, error)
}

// Picture is a file, or what is to be in one.
type Picture struct {
	Path string
	// Type is the media type of Data.
	Type string
	Data []byte
}

// The pictures that agents take, and what the names of their files end with.
var endings = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// IsPicture reports whether a client can be given pictures of a media type.
func IsPicture(media string) bool { return endings[media] != "" }

// PictureType returns the media type of a picture by the name of its file, or ""
// when it is none.
func PictureType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// Picture returns the file of a picture. One that is only in the conversation is
// written into the directory of the session first.
func (a *Agent) Picture(ctx context.Context, ref string) (protocol.AgentPictureResult, *protocol.Error) {
	var none protocol.AgentPictureResult
	src, ok := a.source().(Pictured)
	if !ok {
		return none, failure(ErrNotFound)
	}
	p, err := src.Picture(ctx, ref)
	if err != nil {
		return none, failure(err)
	}
	if p.Path != "" {
		return protocol.AgentPictureResult{Path: p.Path}, nil
	}
	ending := endings[p.Type]
	if ending == "" || len(p.Data) == 0 || len(p.Data) > maxPicture {
		return none, failure(ErrNotFound)
	}
	dir := a.folder()
	if dir == "" {
		return none, protocol.Errorf(protocol.ErrUnavailable, "there is no place for the picture")
	}
	// The same picture is the same file, however often it is asked for.
	sum := sha256.Sum256(p.Data)
	path := filepath.Join(dir, "picture-"+hex.EncodeToString(sum[:8])+ending)
	if info, err := os.Stat(path); err == nil && info.Size() == int64(len(p.Data)) {
		return protocol.AgentPictureResult{Path: path}, nil
	}
	if err := writeWhole(path, p.Data); err != nil {
		return none, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	return protocol.AgentPictureResult{Path: path}, nil
}

// writeWhole makes a file that nobody sees before all of it is there.
func writeWhole(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".picture-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closing := f.Close(); err == nil {
		err = closing
	}
	if err == nil {
		err = statefile.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
