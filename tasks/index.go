package tasks

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

// indexedFile is a file row from the fileexplorer replica. Paths are
// slash-separated and relative to the configured filesystem root.
type indexedFile struct {
	path  string
	name  string
	size  int64
	mtime int64
}

type indexedFileRow struct {
	Path  string `db:"path"`
	Name  string `db:"name"`
	Size  int64  `db:"size"`
	Mtime int64  `db:"mtime"`
}

type fileIndex struct {
	db *sqlx.DB
}

// create file index
func openFileIndex(ctx context.Context, databasePath string) (*fileIndex, error) {
	dsn, err := readOnlySQLiteDSN(databasePath)
	if err != nil {
		return nil, fmt.Errorf("resolve fileexplorer database path: %w", err)
	}

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open fileexplorer database: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("open fileexplorer database: %w", err)
	}

	return &fileIndex{db: sqlx.NewDb(sqlDB, "sqlite")}, nil
}

func readOnlySQLiteDSN(databasePath string) (string, error) {
	absolutePath, err := filepath.Abs(databasePath)
	if err != nil {
		return "", err
	}
	dsn := &url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(absolutePath),
	}
	query := dsn.Query()
	query.Set("mode", "ro")
	dsn.RawQuery = query.Encode()
	return dsn.String(), nil
}

// filter to a subdirectory root
func (i *fileIndex) FilePaths(ctx context.Context, root string) ([]string, error) {
	files, err := i.regularFiles(ctx)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, file := range files {
		//paths[n] = file.path
		if strings.HasPrefix(file.path, root) && file.path != "" && file.path != root {
			paths = append(paths, file.path)
		}
	}
	return paths, nil
}

func (i *fileIndex) regularFiles(ctx context.Context) ([]indexedFile, error) {
	if i == nil || i.db == nil {
		return nil, fmt.Errorf("fileexplorer index is not open")
	}
	var rows []indexedFileRow
	if err := i.db.SelectContext(ctx, &rows,
		"SELECT path, name, size, mtime FROM files WHERE is_dir = 0 ORDER BY path COLLATE BINARY"); err != nil {
		return nil, fmt.Errorf("query fileexplorer index: %w", err)
	}
	files := make([]indexedFile, 0, len(rows))
	for _, row := range rows {
		files = append(files, indexedFile{path: row.Path, name: row.Name, size: row.Size, mtime: row.Mtime})
	}
	return files, nil
}

// directoryPaths returns the manifest's directory rows (is_dir = 1) in the
// same deterministic binary path order as the file listing.
func (i *fileIndex) directoryPaths(ctx context.Context) ([]string, error) {
	if i == nil || i.db == nil {
		return nil, fmt.Errorf("fileexplorer index is not open")
	}
	var paths []string
	if err := i.db.SelectContext(ctx, &paths,
		"SELECT path FROM files WHERE is_dir = 1 ORDER BY path COLLATE BINARY"); err != nil {
		return nil, fmt.Errorf("query fileexplorer index: %w", err)
	}
	if paths == nil {
		paths = make([]string, 0)
	}
	return paths, nil
}

func (i *fileIndex) close() error {
	if i == nil || i.db == nil {
		return nil
	}
	return i.db.Close()
}
