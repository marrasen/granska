package browse

import (
	"context"
	"errors"

	"github.com/marrasen/granska/internal/model"
)

// ours is the commit whose files a spot is in, which must be the project's own.
func (f *Flow) ours(at model.Spot) (string, error) {
	if at.Outside {
		return "", errors.New("history is only available for the project's own files, and this file is from a library")
	}
	return f.commit(at.Old), nil
}

// Blame says which commit last changed each line of the file at a spot.
func (f *Flow) Blame(ctx context.Context, at model.Spot) (model.Blame, error) {
	commit, err := f.ours(at)
	if err != nil {
		return model.Blame{}, err
	}
	return f.world.Blame(ctx, commit, at.Path)
}

// History is the commits that changed the file at a spot, the newest first.
func (f *Flow) History(ctx context.Context, at model.Spot) ([]model.Commit, error) {
	commit, err := f.ours(at)
	if err != nil {
		return nil, err
	}
	return f.world.History(ctx, commit, at.Path)
}
