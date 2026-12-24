package queryproxy

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

func inWorkspace() context.Context {
	return workspace.With(viewer(), workspace.Workspace{ID: uuid.New()})
}

func sameUIDInTwoWorkspaces(t *testing.T, uid string, a, b datasource.Datasource, opts ...RunnerOption) (*Runner, context.Context, context.Context) {
	t.Helper()
	reg := newRegistry(t)
	ctxA, ctxB := inWorkspace(), inWorkspace()
	if err := reg.AddWorkspaceFile(ctxA, inst(uid, a)); err != nil {
		t.Fatal(err)
	}
	if err := reg.AddWorkspaceFile(ctxB, inst(uid, b)); err != nil {
		t.Fatal(err)
	}
	return NewRunner(reg, quiet(), append([]RunnerOption{WithSlots(NewSlots(nil, nil))}, opts...)...), ctxA, ctxB
}

func namedServices(names ...string) *serviceDS {
	return &serviceDS{fakeDS: &fakeDS{typ: "tempo"}, list: func(datasource.ServiceRequest) (datasource.ServiceList, error) {
		return datasource.ServiceList{Signal: "traces", Field: "service.name", Values: names}, nil
	}}
}

func TestServicesOfTheSameUIDAreNeverSharedBetweenWorkspaces(t *testing.T) {
	t.Parallel()
	a, b := namedServices("alpha"), namedServices("beta")
	r, ctxA, ctxB := sameUIDInTwoWorkspaces(t, "tempo", a, b, WithServicesTimeout(time.Minute))
	req := ServicesRequest{Datasource: "tempo", Signal: "traces"}
	for range 2 {
		for ctx, want := range map[context.Context][]string{ctxA: {"alpha"}, ctxB: {"beta"}} {
			got, err := r.Services(ctx, req)
			if err != nil || !reflect.DeepEqual(got.Services, want) {
				t.Errorf("Services = %v, %v, want %v", got.Services, err, want)
			}
		}
	}
	if len(a.calls()) != 1 || len(b.calls()) != 1 {
		t.Errorf("reads = %d and %d, want one each", len(a.calls()), len(b.calls()))
	}
}

func TestAServerOwnedDatasourceIsReadOncePerWorkspaceForServices(t *testing.T) {
	t.Parallel()
	shared := namedServices("audit")
	reg := newRegistry(t, inst("tempo", shared))
	r := NewRunner(reg, quiet(), WithSlots(NewSlots(nil, nil)), WithServicesTimeout(time.Minute))
	req := ServicesRequest{Datasource: "tempo", Signal: "traces"}
	for _, ctx := range []context.Context{inWorkspace(), inWorkspace(), inWorkspace()} {
		if _, err := r.Services(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(shared.calls()); n != 3 {
		t.Errorf("%d reads, want one per workspace", n)
	}
}

func TestVariableValuesOfTheSameUIDAreNeverSharedBetweenWorkspaces(t *testing.T) {
	t.Parallel()
	valuesOf := func(v string) *fakeDS {
		return &fakeDS{typ: "prometheus", values: func(datasource.Query) ([]string, error) { return []string{v}, nil }}
	}
	a, b := valuesOf("alpha"), valuesOf("beta")
	r, ctxA, ctxB := sameUIDInTwoWorkspaces(t, "prom", a, b, WithValueCache())
	d := dash(nil, spec.Variable{Name: "q", Type: spec.QueryVariable, Datasource: "prom", Query: "names"})
	for range 2 {
		for ctx, want := range map[context.Context]string{ctxA: "alpha", ctxB: "beta"} {
			options, _, err := r.VariableValues(ctx, d, "q", hour, nil, datasource.QueryUser{})
			if got := spec.OptionValues(options); err != nil || !reflect.DeepEqual(got, []string{want}) {
				t.Errorf("VariableValues = %v, %v, want %s", got, err, want)
			}
		}
	}
	if len(a.seen()) != 1 || len(b.seen()) != 1 {
		t.Errorf("reads = %d and %d, want one each", len(a.seen()), len(b.seen()))
	}
}
