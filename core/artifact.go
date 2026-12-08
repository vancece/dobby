package core

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const artifactThreshold = 200_000
const artifactPreview = 800

type ArtifactStore struct{ Dir string }

func NewArtifactStore(dir string) (*ArtifactStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &ArtifactStore{Dir: dir}, nil
}

// MaybeStore writes oversized tool output to disk and returns a short reference.
func (a *ArtifactStore) MaybeStore(runID, content string) (string, int, string, error) {
	if len(content) <= artifactThreshold {
		return content, 0, "", nil
	}
	name := fmt.Sprintf("%s_%d.txt", runID, time.Now().UnixNano())
	path := filepath.Join(a.Dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return content, 0, "", err
	}
	preview := content[:artifactPreview]
	return fmt.Sprintf("[Large result %d chars stored at %s; use repo.read to inspect]\n%s", len(content), path, preview),
		len(content), path, nil
}
