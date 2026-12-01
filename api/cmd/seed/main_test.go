package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/devseed"
	"github.com/aidan-bailey/weaver/internal/model"
)

type mockSeedUserLookup struct {
	byEmail map[string]*model.User
	all     []model.User
	listErr error
}

func (m *mockSeedUserLookup) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if u, ok := m.byEmail[email]; ok {
		return u, nil
	}
	return nil, model.ErrNotFound
}

func (m *mockSeedUserLookup) ListAll(_ context.Context) ([]model.User, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.all, nil
}

func TestParseFlags(t *testing.T) {
	var usage bytes.Buffer
	defaults, err := parseFlags(nil, &usage)
	if err != nil {
		t.Fatalf("parseFlags(nil) unexpected error: %v", err)
	}
	if !reflect.DeepEqual(defaults, devseed.DefaultOptions()) {
		t.Fatalf("expected default options %+v, got %+v", devseed.DefaultOptions(), defaults)
	}

	opts, err := parseFlags([]string{
		"-seed=99",
		"-namespaces=3",
		"-repos=4",
		"-projects=2",
		"-tasks=10",
		"-only=namespaces,tasks",
	}, &usage)
	if err != nil {
		t.Fatalf("parseFlags unexpected error: %v", err)
	}
	want := devseed.Options{
		Seed:                 99,
		Namespaces:           3,
		ReposPerNamespace:    4,
		ProjectsPerNamespace: 2,
		TasksPerProject:      10,
		Only:                 []string{"namespaces", "tasks"},
	}
	if !reflect.DeepEqual(opts, want) {
		t.Fatalf("got %+v, want %+v", opts, want)
	}

	if _, err := parseFlags([]string{"-unknown-flag"}, &usage); err == nil {
		t.Fatal("expected error for unknown flag")
	}

	// Help outputs usage text and returns flag.ErrHelp
	var helpBuf bytes.Buffer
	_, err = parseFlags([]string{"-h"}, &helpBuf)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("expected flag.ErrHelp for -h, got %v", err)
	}
	if !strings.Contains(helpBuf.String(), "-namespaces") || !strings.Contains(helpBuf.String(), "-only") {
		t.Fatalf("expected usage text with flags, got %q", helpBuf.String())
	}

	// Invalid option counts, unknown stages, and stray positional arguments fail fast in parseFlags
	for _, bad := range [][]string{
		{"-tasks=-1"},
		{"-only=bogus"},
		{"tasks"},
	} {
		if _, err := parseFlags(bad, &usage); err == nil {
			t.Fatalf("expected parseFlags(%v) to fail validation", bad)
		}
	}
}

func TestResolveAdminActor(t *testing.T) {
	admin := model.User{
		ID:         uuid.New(),
		Email:      "admin@weaver.local",
		GlobalRole: model.RoleAdmin,
	}
	regular := model.User{
		ID:         uuid.New(),
		Email:      "user@weaver.local",
		GlobalRole: model.RoleUser,
	}

	store := &mockSeedUserLookup{
		byEmail: map[string]*model.User{admin.Email: &admin},
		all:     []model.User{regular, admin},
	}

	// Lookup by explicit admin email
	actor, err := resolveAdminActor(context.Background(), store, admin.Email)
	if err != nil {
		t.Fatalf("unexpected error with AdminEmail: %v", err)
	}
	if actor.UserID != admin.ID || actor.Email != admin.Email || actor.GlobalRole != model.RoleAdmin {
		t.Fatalf("unexpected actor: %+v", actor)
	}

	// Fallback to first RoleAdmin in ListAll when AdminEmail is empty
	actor2, err := resolveAdminActor(context.Background(), store, "")
	if err != nil {
		t.Fatalf("unexpected error with empty AdminEmail: %v", err)
	}
	if actor2.UserID != admin.ID {
		t.Fatalf("expected admin %s from ListAll fallback, got %s", admin.ID, actor2.UserID)
	}

	// Error when no admin exists
	noAdmin := &mockSeedUserLookup{
		byEmail: map[string]*model.User{},
		all:     []model.User{regular},
	}
	if _, err := resolveAdminActor(context.Background(), noAdmin, ""); err == nil {
		t.Fatal("expected error when no admin user exists")
	}

	listBoom := errors.New("db query failed")
	if _, err := resolveAdminActor(context.Background(), &mockSeedUserLookup{listErr: listBoom}, ""); !errors.Is(err, listBoom) {
		t.Fatalf("expected wrapped listBoom, got %v", err)
	}
}
