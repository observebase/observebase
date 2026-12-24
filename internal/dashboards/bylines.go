package dashboards

import (
	"cmp"
	"context"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
)

func (s *Service) withAgents(ctx context.Context, by auth.Principal, creators []*Creator, versions []*VersionMeta) error {
	actors := make([]actor.Actor, 0, len(creators)+len(versions))
	for _, c := range creators {
		actors = append(actors, creatorActor(*c))
	}
	for _, v := range versions {
		actors = append(actors, versionActor(*v))
	}
	pointers := make([]*actor.Actor, len(actors))
	for i := range actors {
		pointers[i] = &actors[i]
	}
	err := actor.Resolve(ctx, s.store.db.Queries(), s.access.Sight(by), pointers...)
	for i, c := range creators {
		c.Agent = actors[i].Agent
	}
	for i, v := range versions {
		v.Agent = actors[len(creators)+i].Agent
	}
	return err
}

func (s *Service) Named(ctx context.Context, by auth.Principal, d Dashboard, v Version, err error) (Dashboard, Version, error) {
	err = cmp.Or(err, s.withAgents(ctx, by, []*Creator{&d.Creator}, []*VersionMeta{&v.VersionMeta}))
	return d, v, err
}

func (s *Service) namedSave(ctx context.Context, by auth.Principal, res SaveResult, err error) (SaveResult, error) {
	res.Dashboard, res.Version, err = s.Named(ctx, by, res.Dashboard, res.Version, err)
	return res, err
}

func pointersOf(versions []VersionMeta) []*VersionMeta {
	out := make([]*VersionMeta, len(versions))
	for i := range versions {
		out[i] = &versions[i]
	}
	return out
}

func creatorsOf(items []ListItem) []*Creator {
	out := make([]*Creator, len(items))
	for i := range items {
		out[i] = &items[i].Creator
	}
	return out
}
