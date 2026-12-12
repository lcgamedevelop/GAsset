package thumbnails

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/media"
)

const deliveryLimit = 64
const deliveryTTL = 45 * time.Second
const deliveryGrace = 5 * time.Second

type delivery struct {
	ref     previewSource
	markers []sourceMarker
	png     []byte
	content string
	timer   *time.Timer
	expires time.Time
}

func (s *Service) deliver(ctx context.Context, ref previewSource, meta cachedPreview, content string,
	pixels []byte, request Request) (Artifact, error) {
	if err := s.verify(ctx, ref, meta.Markers); err != nil {
		return Artifact{}, err
	}
	result := Artifact{Revision: meta.Revision, Info: meta.Info, validate: func(ctx context.Context) error {
		return s.verify(ctx, ref, meta.Markers)
	}}
	if request.KnownRevision == result.Revision && request.KnownRevision != "" {
		result.Unchanged = true
		return result, nil
	}
	var err error
	if ref.deliveryBounds < ref.bounds {
		pixels, err = media.ThumbnailWithin(pixels, ref.deliveryBounds, 256*256)
		if err != nil {
			return Artifact{}, err
		}
	}
	result.PNG = pixels
	if !request.Delivery {
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return Artifact{}, context.Canceled
	}
	if len(s.deliveries) >= deliveryLimit {
		return Artifact{}, errors.New("thumbnail delivery limit reached")
	}
	result.Key = rand.Text()
	lease := &delivery{ref: ref, markers: meta.Markers, png: pixels, content: content}
	s.deliveries[result.Key] = lease
	s.cacheMu.Lock()
	if store := s.stores[generatedStore]; store != nil {
		store.pins[content]++
	}
	s.cacheMu.Unlock()
	s.renewDelivery(result.Key, lease, deliveryTTL)
	return result, nil
}

func (s *Service) renewDelivery(key string, lease *delivery, span time.Duration) {
	lease.expires = time.Now().Add(span)
	if lease.timer == nil {
		lease.timer = time.AfterFunc(span, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.deliveries[key] != lease {
				return
			}
			if remaining := time.Until(lease.expires); remaining > 0 {
				lease.timer.Reset(remaining)
			} else {
				s.dropDelivery(key)
			}
		})
	} else {
		lease.timer.Reset(span)
	}
}

func (s *Service) dropDelivery(key string) {
	lease := s.deliveries[key]
	if lease == nil {
		return
	}
	lease.timer.Stop()
	delete(s.deliveries, key)
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if store := s.stores[generatedStore]; store != nil {
		store.pins[lease.content]--
		if store.pins[lease.content] <= 0 {
			delete(store.pins, lease.content)
		}
	}
}

func (s *Service) ReleaseDelivery(scope, binding, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if lease := s.deliveries[key]; lease != nil && lease.ref.owner.Scope == scope && lease.ref.access.Binding == binding {
		s.dropDelivery(key)
	}
}

func (s *Service) Read(ctx context.Context, scope, key string, offset, limit int) ([]byte, bool, error) {
	return s.ReadBound(ctx, scope, "", key, offset, limit)
}

func (s *Service) ReadBound(ctx context.Context, scope, binding, key string, offset, limit int) ([]byte, bool, error) {
	s.mu.Lock()
	lease := s.deliveries[key]
	s.mu.Unlock()
	if lease == nil || lease.ref.owner.Scope != scope || lease.ref.access.Binding != binding {
		return nil, false, errors.New("thumbnail artifact is unavailable in this scope")
	}
	if offset < 0 || offset > len(lease.png) || limit < 1 || limit > 64<<10 {
		return nil, false, errors.New("invalid thumbnail byte range")
	}
	endWork, err := lease.ref.session.BeginWork()
	if err != nil {
		return nil, false, err
	}
	defer endWork()
	if err := s.verify(ctx, lease.ref, lease.markers); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deliveries[key] != lease || time.Now().After(lease.expires) {
		return nil, false, errors.New("thumbnail delivery expired")
	}
	end := min(len(lease.png), offset+limit)
	last := end == len(lease.png)
	span := deliveryTTL
	if last {
		span = deliveryGrace
	}
	s.renewDelivery(key, lease, span)
	return lease.png[offset:end], last, nil
}
