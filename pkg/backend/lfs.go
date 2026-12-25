package backend

import (
	"context"
	"errors"
	"io"
	"path"
	"path/filepath"
	"strconv"

	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/lfs"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/storage"
	"ssws.dev/soft/pkg/store"
)

// lfsBatchSize is how many objects one LFS batch request asks for.
const lfsBatchSize = 20

// StoreRepoMissingLFSObjects stores missing LFS objects for a repository.
func StoreRepoMissingLFSObjects(ctx context.Context, repo proto.Repository, dbx *db.DB, store store.Store, lfsClient lfs.Client) error {
	cfg := config.FromContext(ctx)
	repoID := strconv.FormatInt(repo.ID(), 10)
	lfsRoot := filepath.Join(cfg.DataPath, "lfs", repoID)

	// TODO: support S3 storage
	strg := storage.NewLocalStorage(lfsRoot)
	pointerChan := make(chan lfs.PointerBlob)
	errChan := make(chan error, 1)
	r, err := repo.Open()
	if err != nil {
		return err
	}

	go lfs.SearchPointerBlobs(ctx, r, pointerChan, errChan)

	// recorded holds the oids that already have a row, so an object whose
	// file went missing is fetched again without inserting a second row.
	recorded := make(map[string]bool)
	download := func(pointers []lfs.Pointer) error {
		if len(pointers) == 0 {
			return nil
		}
		return lfsClient.Download(ctx, pointers, func(p lfs.Pointer, content io.ReadCloser, objectError error) error {
			if objectError != nil {
				return objectError
			}

			defer content.Close() //nolint: errcheck
			return dbx.TransactionContext(ctx, func(tx *db.Tx) error {
				if !recorded[p.Oid] {
					if err := store.CreateLFSObject(ctx, tx, repo.ID(), p.Oid, p.Size); err != nil {
						return db.WrapError(err)
					}
				}

				_, err := strg.Put(path.Join("objects", p.RelativePath()), content)
				return err
			})
		})
	}

	// Batch requests are limited to lfsBatchSize objects. The scan is drained
	// even after a failure so the scanner's goroutines can finish.
	var (
		batch   []lfs.Pointer
		queued  = make(map[string]bool)
		loopErr error
	)
	for pointer := range pointerChan {
		if loopErr != nil || queued[pointer.Oid] {
			continue
		}

		obj, err := store.GetLFSObjectByOid(ctx, dbx, repo.ID(), pointer.Oid)
		if err != nil && !errors.Is(err, db.ErrRecordNotFound) {
			loopErr = db.WrapError(err)
			continue
		}
		hasRow := obj.ID != 0

		exist, err := strg.Exists(path.Join("objects", pointer.RelativePath()))
		if err != nil {
			loopErr = err
			continue
		}

		switch {
		case exist && hasRow:
			// Already stored and recorded.
		case exist:
			if err := store.CreateLFSObject(ctx, dbx, repo.ID(), pointer.Oid, pointer.Size); err != nil {
				loopErr = db.WrapError(err)
			}
		default:
			recorded[pointer.Oid] = hasRow
			queued[pointer.Oid] = true
			batch = append(batch, pointer.Pointer)
			if len(batch) >= lfsBatchSize {
				loopErr = download(batch)
				batch = nil
			}
		}
	}
	if loopErr != nil {
		return loopErr
	}

	// The scan rarely ends on a batch boundary: fetch what is left.
	if err := download(batch); err != nil {
		return err
	}

	if err, ok := <-errChan; ok {
		return err
	}

	return nil
}
