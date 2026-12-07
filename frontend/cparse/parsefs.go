package cparse

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
)

// ParseFS parses the file name of fsys. It is Parse with the source read from
// a file system: name is a slash-separated fs.FS path, it is the name
// positions carry, and, unless cfg.SourceDir is set, quoted includes are
// searched first in the directory of name inside fsys. A file that cannot be
// read, or is larger than the source limit, is an error (not a Diagnostic), as
// a bad Config is.
func ParseFS(ctx context.Context, fsys fs.FS, name string, cfg Config) (*Unit, error) {
	src, cfg, err := readSourceFS(fsys, name, cfg)
	if err != nil {
		return nil, err
	}
	return Parse(ctx, name, src, cfg)
}

// PreprocessFS is Preprocess with the source read from a file system; see
// ParseFS.
func PreprocessFS(ctx context.Context, fsys fs.FS, name string, cfg Config) (*Preprocessed, error) {
	src, cfg, err := readSourceFS(fsys, name, cfg)
	if err != nil {
		return nil, err
	}
	return Preprocess(ctx, name, src, cfg)
}

// readSourceFS reads the main source and fills in SourceDir.
func readSourceFS(fsys fs.FS, name string, cfg Config) ([]byte, Config, error) {
	if fsys == nil {
		return nil, cfg, fmt.Errorf("cparse: nil file system")
	}
	if err := cfg.Validate(); err != nil {
		return nil, cfg, err
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, cfg, err
	}
	defer f.Close()
	limit := cfg.Limits.sourceBytes()
	src, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, cfg, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	if int64(len(src)) > limit {
		return nil, cfg, fmt.Errorf("cparse: %s is larger than %d bytes", name, limit)
	}
	if cfg.SourceDir == nil {
		dir := path.Dir(name)
		if dir == "." {
			cfg.SourceDir = fsys
		} else if sub, err := fs.Sub(fsys, dir); err == nil {
			cfg.SourceDir = sub
		}
	}
	return src, cfg, nil
}
