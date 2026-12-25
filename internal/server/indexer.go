package server

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/app/internal/tools"
)

const (
	indexerMaxFileSizeBytes = 10 * 1024 * 1024 // 10 MB
	indexerMaxTextRunes     = 64 * 1024        // 64K chars
	indexerMaxDepth         = 6
)

var indexerSupportedExts = map[string]bool{
	".md":   true,
	".txt":  true,
	".docx": true,
	".xlsx": true,
	".pptx": true,
	".pdf":  true,
}

var indexerSkipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".venv":        true,
	"venv":         true,
	"dist":         true,
	"build":        true,
	"__pycache__":  true,
	"target":       true,
	".obsidian":    true,
}

// IndexStats summarizes an incremental indexing run for a doc_source.
type IndexStats struct {
	SourceID string `json:"source_id"`
	Scanned  int    `json:"scanned"`
	Indexed  int    `json:"indexed"`
	Skipped  int    `json:"skipped"`
	Removed  int    `json:"removed"`
}

// PersonalIndexer incrementally indexes configured doc_sources into assistant.db.
type PersonalIndexer struct {
	db *store.AssistantDB
	mu sync.Mutex
}

// NewPersonalIndexer creates an indexer backed by AssistantDB.
func NewPersonalIndexer(db *store.AssistantDB) *PersonalIndexer {
	return &PersonalIndexer{db: db}
}

// IndexSource incrementally indexes a single configured doc_source by ID.
func (idx *PersonalIndexer) IndexSource(ctx context.Context, sourceID string) (IndexStats, error) {
	if idx == nil || idx.db == nil {
		return IndexStats{}, fmt.Errorf("indexer: assistant_db not initialized")
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	sources, err := idx.db.ListDocSources()
	if err != nil {
		return IndexStats{}, err
	}
	var target *store.DocSource
	for i := range sources {
		if sources[i].ID == sourceID {
			target = &sources[i]
			break
		}
	}
	if target == nil {
		return IndexStats{}, fmt.Errorf("doc source not found: %s", sourceID)
	}

	root := filepath.Clean(target.RootPath)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return IndexStats{}, fmt.Errorf("doc source root unavailable: %s", root)
	}

	existing, err := idx.db.GetDocFileMtimes(target.ID)
	if err != nil {
		return IndexStats{}, err
	}

	seen := make(map[string]bool)
	stats := IndexStats{SourceID: target.ID}

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := d.Name()
		if d.IsDir() {
			if path != root {
				if strings.HasPrefix(name, ".") || indexerSkipDirs[strings.ToLower(name)] {
					return filepath.SkipDir
				}
				rel, err := filepath.Rel(root, path)
				if err == nil {
					depth := strings.Count(filepath.ToSlash(rel), "/") + 1
					if depth > indexerMaxDepth {
						return filepath.SkipDir
					}
				}
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(name))
		if !indexerSupportedExts[ext] {
			return nil
		}
		stats.Scanned++

		fi, err := d.Info()
		if err != nil {
			stats.Skipped++
			return nil
		}
		if fi.Size() > indexerMaxFileSizeBytes || fi.Size() == 0 {
			stats.Skipped++
			return nil
		}

		cleanPath := filepath.Clean(path)
		seen[cleanPath] = true
		mtime := fi.ModTime().Unix()

		if prev, ok := existing[cleanPath]; ok && prev.MTime == mtime && prev.SizeBytes == fi.Size() {
			stats.Skipped++
			return nil
		}

		text, err := tools.ExtractDocumentText(ctx, cleanPath, indexerMaxTextRunes)
		if err != nil {
			stats.Skipped++
			return nil
		}
		if err := idx.db.UpsertDocFile(store.DocFile{
			Path:      cleanPath,
			SourceID:  target.ID,
			FileName:  name,
			Ext:       ext,
			MTime:     mtime,
			SizeBytes: fi.Size(),
			Content:   text,
		}); err != nil {
			stats.Skipped++
			return nil
		}
		stats.Indexed++
		return nil
	})
	if walkErr != nil && walkErr != context.Canceled && walkErr != context.DeadlineExceeded {
		return stats, walkErr
	}

	var stale []string
	for p := range existing {
		if !seen[p] {
			stale = append(stale, p)
		}
	}
	if len(stale) > 0 {
		_ = idx.db.DeleteDocFilesByPaths(stale)
		stats.Removed = len(stale)
	}

	_ = idx.db.UpdateDocSourceLastScan(target.ID, time.Now().Unix())
	return stats, nil
}

// IndexFile indexes or refreshes a single file belonging to a source.
func (idx *PersonalIndexer) IndexFile(ctx context.Context, sourceID, filePath string) error {
	if idx == nil || idx.db == nil {
		return fmt.Errorf("indexer: assistant_db not initialized")
	}
	cleanPath := filepath.Clean(filePath)
	fi, err := os.Stat(cleanPath)
	if err != nil || fi.IsDir() {
		return fmt.Errorf("file unavailable: %s", cleanPath)
	}
	if fi.Size() > indexerMaxFileSizeBytes {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(cleanPath))
	if !indexerSupportedExts[ext] {
		return nil
	}
	text, err := tools.ExtractDocumentText(ctx, cleanPath, indexerMaxTextRunes)
	if err != nil {
		return err
	}
	return idx.db.UpsertDocFile(store.DocFile{
		Path:      cleanPath,
		SourceID:  sourceID,
		FileName:  filepath.Base(cleanPath),
		Ext:       ext,
		MTime:     fi.ModTime().Unix(),
		SizeBytes: fi.Size(),
		Content:   text,
	})
}

// IndexAllEnabled incrementally reindexes all enabled doc_sources.
func (idx *PersonalIndexer) IndexAllEnabled(ctx context.Context) ([]IndexStats, error) {
	if idx == nil || idx.db == nil {
		return nil, fmt.Errorf("indexer: assistant_db not initialized")
	}
	sources, err := idx.db.ListDocSources()
	if err != nil {
		return nil, err
	}
	var out []IndexStats
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		st, err := idx.IndexSource(ctx, src.ID)
		if err != nil {
			continue
		}
		out = append(out, st)
	}
	return out, nil
}
