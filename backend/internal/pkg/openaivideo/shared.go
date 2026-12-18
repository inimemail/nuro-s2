package openaivideo

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"sync"
	"time"
)

var ErrUnavailable = errors.New("video storage unavailable")
var ErrQuota = errors.New("video quota exceeded")

type SharedStore interface {
	Put(context.Context, OwnerHash, string, []byte) (time.Time, time.Time, error)
	Read(context.Context, OwnerHash, string) ([]byte, func(), error)
	Remove(context.Context, OwnerHash, string) (bool, error)
}

func (o OwnerHash) MACs(secret []byte) ([]byte, []byte) {
	mac := hmac.New(sha256.New, secret)
	mac.Write(o.keyHash[:])
	key := mac.Sum(nil)
	mac.Reset()
	mac.Write(o.userHash[:])
	return key, mac.Sum(nil)
}

// Production must never silently fall back to process-local files.
func NewSharedStore(shared SharedStore) *Store {
	s := NewStore()
	s.requireShared = true
	s.shared = shared
	return s
}
func (s *Store) SharedEnabled() bool { return s != nil && s.requireShared }
func (s *Store) ReadShared(ctx context.Context, o OwnerHash, id string) ([]byte, func(), error) {
	if !IsStagedFileID(id) {
		return nil, nil, nil
	}
	if s == nil || s.shared == nil || !s.reserveWorking(s.maxFile) {
		return nil, nil, ErrUnavailable
	}
	data, release, err := s.shared.Read(ctx, o, id)
	if data == nil || err != nil {
		s.releaseWorking(s.maxFile)
		if release != nil {
			release()
		}
		return nil, nil, err
	}
	s.releaseWorking(s.maxFile - int64(len(data)))
	return data, sync.OnceFunc(func() { s.releaseWorking(int64(len(data))); release() }), nil
}
