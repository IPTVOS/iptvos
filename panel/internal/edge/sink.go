// Package edge holds the seam between the player API and the database: the
// writes the player API makes while it serves players.
package edge

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Sink takes every write the streaming side makes while it serves players.
// It is the database (Local).
type Sink interface {
	// LockLineISP stores the provider a line with the ISP lock first used.
	LockLineISP(ctx context.Context, userID, asn int64, name string) error
	// BindDevice ties a set-top box to its serial and device id (first sign-in).
	BindDevice(ctx context.Context, deviceID int64, serial, devID string) error
	// TouchDevice notes a set-top box's model and address at sign-in.
	TouchDevice(ctx context.Context, deviceID int64, model, ip string) error
	// SetAdultPin changes a line's adult PIN; the updated line is returned.
	SetAdultPin(ctx context.Context, userID int64, hash string) (*store.User, error)
	// SetParentPin changes the parental PIN of a line's box; the updated line is returned.
	SetParentPin(ctx context.Context, userID int64, pin string) (*store.User, error)
	// TakeBoxMessage hands out the oldest message waiting for a line's box
	// (store.ErrNotFound: none); TakeBoxNotice notes a notice as shown there
	// (false: it was before).
	TakeBoxMessage(ctx context.Context, userID int64) (*store.BoxMessage, error)
	TakeBoxNotice(ctx context.Context, userID int64, key string) (bool, error)
	// TakeBoxCommand hands out the oldest command due for a line's box
	// (store.ErrNotFound: none); ConfirmBoxCommand notes the box's answer,
	// MarkBoxCommandsOld that a box asked which knows no commands.
	TakeBoxCommand(ctx context.Context, userID int64, by string) (*store.BoxCommand, error)
	ConfirmBoxCommand(ctx context.Context, userID, id int64, unsupported bool) (bool, error)
	MarkBoxCommandsOld(ctx context.Context, userID int64) error
	// SaveBoxSettings stores what the viewer chose on a box.
	SaveBoxSettings(ctx context.Context, deviceID int64, v map[string]string) error
	// SaveProgress / DeleteProgress: where a line stopped watching a title.
	SaveProgress(ctx context.Context, userID int64, key string, pos, dur float64) error
	DeleteProgress(ctx context.Context, userID int64, key string) error
	// AddVODPlay counts a play of a library title (statistics).
	AddVODPlay(ctx context.Context, day time.Time, itemID int64) error
	// SyncActiveConnections mirrors the live connection counts per line.
	SyncActiveConnections(ctx context.Context, counts map[int64]int) error
}

// ErrUnavailable: a write only the panel may make, while it is unreachable.
var ErrUnavailable = errors.New("the panel is unreachable: try again later")

// Local writes straight to the database.
type Local struct{ *store.Store }

func (l Local) SetAdultPin(ctx context.Context, userID int64, hash string) (*store.User, error) {
	return l.UpdateUser(ctx, userID, store.UserPatch{AdultPinHash: &hash})
}

func (l Local) SetParentPin(ctx context.Context, userID int64, pin string) (*store.User, error) {
	return l.UpdateUser(ctx, userID, store.UserPatch{ParentPin: &pin})
}

var _ Sink = Local{}
