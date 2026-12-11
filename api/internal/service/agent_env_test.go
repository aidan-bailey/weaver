package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestCheckAgentEnvValue(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantKey string // "" = accepted
	}{
		{"empty", "", ""},
		{"at the limit", strings.Repeat("a", 8192), ""},
		{"over the limit", strings.Repeat("a", 8193), "agent_env_value_too_long"},
		{"newline", "a\nb", "agent_env_value_invalid"},
		{"NUL", "a\x00b", "agent_env_value_invalid"},
		{"tab", "a\tb", "agent_env_value_invalid"},
		{"carriage return", "a\rb", "agent_env_value_invalid"},
		{"multibyte", "日本", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkAgentEnvValue(tc.value)
			if tc.wantKey == "" {
				if err != nil {
					t.Fatalf("got %v, want nil", err)
				}
				return
			}
			key, params := model.ErrorKey(err)
			if key != tc.wantKey || !errors.Is(err, model.ErrValidation) {
				t.Fatalf("got key %q (%v), want %q as a validation error", key, err, tc.wantKey)
			}
			if tc.wantKey == "agent_env_value_too_long" && params["max"] != "8192" {
				t.Errorf("max = %q, want 8192", params["max"])
			}
		})
	}
}

func TestEffectiveAgentEnv_Precedence(t *testing.T) {
	ns, pr, rp := uuid.New(), uuid.New(), uuid.New()
	v := func(scope, name, enc string) model.AgentEnvVar {
		return model.AgentEnvVar{Scope: scope, Name: name, ValueEnc: enc, NamespaceID: &ns, ProjectID: &pr, RepositoryID: &rp}
	}
	in := []model.AgentEnvVar{
		v(model.AgentEnvScopeRepository, "K", "k-repo"),
		v(model.AgentEnvScopeNamespace, "K", "k-ns"),
		v(model.AgentEnvScopeProject, "K", "k-proj"),
		v(model.AgentEnvScopeProject, "P", "p-proj"),
		v(model.AgentEnvScopeNamespace, "P", "p-ns"),
		v(model.AgentEnvScopeNamespace, "api_key", "lower"),
		v(model.AgentEnvScopeRepository, "API_KEY", "upper"),
	}
	var got []string
	for _, e := range effectiveAgentEnv(in) {
		got = append(got, e.Name+"="+e.ValueEnc)
	}
	want := "[API_KEY=upper K=k-repo P=p-proj api_key=lower]"
	if fmt.Sprint(got) != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

func TestResolveAgentEnvPicks(t *testing.T) {
	options := []AgentEnvOption{
		{Name: "A", Scope: model.AgentEnvScopeRepository, Default: true},
		{Name: "B", Scope: model.AgentEnvScopeProject},
		{Name: "C", Scope: model.AgentEnvScopeNamespace, Default: true},
	}
	t.Run("not picked gives the defaults, sorted", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, []string{"ignored"}, false)
		if err != nil || strings.Join(got, ",") != "A,C" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("picked nothing gives none, not nil", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, nil, true)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("got %#v, %v", got, err)
		}
	})
	t.Run("no defaults gives an empty list, not nil", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(nil, nil, false)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("got %#v, %v", got, err)
		}
	})
	t.Run("sorted and de-duplicated", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, []string{"C", "A", "C"}, true)
		if err != nil || strings.Join(got, ",") != "A,C" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("a non-default name in reach is accepted", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, []string{"B"}, true)
		if err != nil || strings.Join(got, ",") != "B" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("a name out of reach", func(t *testing.T) {
		_, err := resolveAgentEnvPicks(options, []string{"NOPE"}, true)
		key, params := model.ErrorKey(err)
		if key != "agent_env_pick_unknown" || params["name"] != "NOPE" || !errors.Is(err, model.ErrValidation) {
			t.Fatalf("got %v (%s %v)", err, key, params)
		}
	})
	t.Run("a name that fails the pattern is refused before the reach check", func(t *testing.T) {
		_, err := resolveAgentEnvPicks(options, []string{"1A"}, true)
		if key, _ := model.ErrorKey(err); key != "agent_env_name_invalid" {
			t.Fatalf("got %v", err)
		}
		_, err = resolveAgentEnvPicks(options, []string{"NOPE", "1A"}, true)
		if key, _ := model.ErrorKey(err); key != "agent_env_name_invalid" {
			t.Fatalf("an invalid name later in the list is found first: %v", err)
		}
	})
	t.Run("the limit counts the list before duplicates are dropped", func(t *testing.T) {
		picks := make([]string, model.MaxAgentEnvNames+1)
		for i := range picks {
			picks[i] = "A"
		}
		_, err := resolveAgentEnvPicks(options, picks, true)
		key, params := model.ErrorKey(err)
		if key != "agent_env_picks_too_many" || params["max"] != "300" {
			t.Fatalf("got %v (%s %v)", err, key, params)
		}
		if _, err := resolveAgentEnvPicks(options, picks[:model.MaxAgentEnvNames], true); err != nil {
			t.Fatalf("300 picks pass: %v", err)
		}
	})
}

// aeFakeStore is an AgentEnvStore for the service's own tests: it answers
// ListInReach with vars (repository, project, namespace, in that order, as the
// real query sorts), DefaultNames with defaults and SessionByAPIKey with
// session, and counts every call.
type aeFakeStore struct {
	vars       []model.AgentEnvVar
	defaults   []string
	session    *model.AgentEnvSession
	sessionErr error
	reachErr   error
	defaultErr error
	calls      int
}

func (f *aeFakeStore) ListByOwner(context.Context, string, uuid.UUID) ([]model.AgentEnvVar, error) {
	f.calls++
	return nil, nil
}
func (f *aeFakeStore) Create(context.Context, *model.AgentEnvVar) error { f.calls++; return nil }
func (f *aeFakeStore) Update(context.Context, string, uuid.UUID, string, *model.AgentEnvVar) error {
	f.calls++
	return nil
}
func (f *aeFakeStore) Delete(context.Context, string, uuid.UUID, string) error { f.calls++; return nil }
func (f *aeFakeStore) ListInReach(context.Context, *uuid.UUID, uuid.UUID, *uuid.UUID) ([]model.AgentEnvVar, error) {
	f.calls++
	return f.vars, f.reachErr
}
func (f *aeFakeStore) Candidates(context.Context, uuid.UUID, uuid.UUID) ([]model.AgentEnvVar, error) {
	f.calls++
	return nil, nil
}
func (f *aeFakeStore) DefaultNames(context.Context, uuid.UUID) ([]string, error) {
	f.calls++
	return f.defaults, f.defaultErr
}
func (f *aeFakeStore) ReplaceDefaultNames(context.Context, uuid.UUID, []string) error {
	f.calls++
	return nil
}
func (f *aeFakeStore) SessionByAPIKey(context.Context, uuid.UUID) (*model.AgentEnvSession, error) {
	f.calls++
	if f.sessionErr != nil {
		return nil, f.sessionErr
	}
	return f.session, nil
}

// aeCipher "encrypts" by prefixing enc:, and fails on a value without it.
type aeCipher struct{}

func (aeCipher) Encrypt(p string) (string, error) { return "enc:" + p, nil }
func (aeCipher) Decrypt(e string) (string, error) {
	if !strings.HasPrefix(e, "enc:") {
		return "", errors.New("bad ciphertext")
	}
	return strings.TrimPrefix(e, "enc:"), nil
}

func aeVar(scope, name, value string, secret bool) model.AgentEnvVar {
	return model.AgentEnvVar{Scope: scope, Name: name, ValueEnc: "enc:" + value, Secret: secret}
}

func TestAgentEnvOptions(t *testing.T) {
	ctx := context.Background()
	ns, project, repo := uuid.New(), uuid.New(), uuid.New()
	store := &aeFakeStore{
		vars: []model.AgentEnvVar{
			aeVar(model.AgentEnvScopeRepository, "CLASH", "r", true),
			aeVar(model.AgentEnvScopeRepository, "R_ONLY", "r", false),
			aeVar(model.AgentEnvScopeProject, "CLASH", "p", true),
			aeVar(model.AgentEnvScopeProject, "P_DEF", "p", true),
			aeVar(model.AgentEnvScopeProject, "P_OFF", "p", false),
			aeVar(model.AgentEnvScopeNamespace, "N_DEF", "n", true),
			aeVar(model.AgentEnvScopeNamespace, "N_OFF", "n", true),
		},
		defaults: []string{"P_DEF", "N_DEF", "CLASH", "GONE"},
	}
	svc := NewAgentEnvService(AgentEnvDeps{Store: store, Cipher: aeCipher{}})
	got, err := svc.Options(ctx, &ns, project, repo)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, o := range got {
		lines = append(lines, fmt.Sprintf("%s/%s/secret=%v/default=%v", o.Name, o.Scope, o.Secret, o.Default))
	}
	want := []string{
		"CLASH/repository/secret=true/default=true",
		"N_DEF/namespace/secret=true/default=true",
		"N_OFF/namespace/secret=true/default=false",
		"P_DEF/project/secret=true/default=true",
		"P_OFF/project/secret=false/default=false",
		"R_ONLY/repository/secret=false/default=true", // a repository's own variable is always a default
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("options:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}

	empty, err := NewAgentEnvService(AgentEnvDeps{Store: &aeFakeStore{}, Cipher: aeCipher{}}).Options(ctx, nil, project, repo)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("nothing in reach: %#v, %v", empty, err)
	}

	boom := errors.New("db down")
	for name, f := range map[string]*aeFakeStore{"reach": {reachErr: boom}, "defaults": {defaultErr: boom}} {
		if _, err := NewAgentEnvService(AgentEnvDeps{Store: f, Cipher: aeCipher{}}).Options(ctx, &ns, project, repo); !errors.Is(err, boom) {
			t.Errorf("%s error: %v", name, err)
		}
	}
}

func TestAgentEnvSessionEnv_RefusedBeforeAnyStoreCall(t *testing.T) {
	keyID := uuid.New()
	cases := map[string]*model.AuthInfo{
		"no auth":         nil,
		"a login":         {UserID: uuid.New()},
		"a system key":    {KeyType: model.KeyTypeSystem, KeyID: keyID, GlobalRole: model.RoleAdmin},
		"a user key, nil": {KeyType: model.KeyTypeUser},
	}
	for name, info := range cases {
		t.Run(name, func(t *testing.T) {
			store := &aeFakeStore{session: &model.AgentEnvSession{EnvNames: []string{"A"}}}
			_, err := NewAgentEnvService(AgentEnvDeps{Store: store, Cipher: aeCipher{}}).SessionEnv(context.Background(), info)
			if !errors.Is(err, model.ErrNotFound) || asKey(err) != "agent_env_session_not_found" {
				t.Fatalf("got %v", err)
			}
			if store.calls != 0 {
				t.Fatalf("the store was called %d times before the refusal", store.calls)
			}
		})
	}
}

func TestAgentEnvSessionEnv(t *testing.T) {
	ctx := context.Background()
	info := &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeUser, KeyID: uuid.New()}
	ns, repo := uuid.New(), uuid.New()
	sess := &model.AgentEnvSession{RowID: uuid.New(), ProjectID: uuid.New(), NamespaceID: &ns, RepositoryID: &repo,
		EnvNames: []string{"ZED", "CLASH", "GONE", "ZED", "ALPHA"}}
	store := &aeFakeStore{session: sess, vars: []model.AgentEnvVar{
		aeVar(model.AgentEnvScopeRepository, "CLASH", "from-repo", true),
		aeVar(model.AgentEnvScopeProject, "ZED", "zed", false),
		aeVar(model.AgentEnvScopeProject, "UNPICKED", "nope", true),
		aeVar(model.AgentEnvScopeNamespace, "CLASH", "from-ns", true),
		aeVar(model.AgentEnvScopeNamespace, "ALPHA", "", true),
	}}
	got, err := NewAgentEnvService(AgentEnvDeps{Store: store, Cipher: aeCipher{}}).SessionEnv(ctx, info)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got.Variables) != "[{ALPHA } {CLASH from-repo} {ZED zed}]" || fmt.Sprint(got.Missing) != "[GONE]" {
		t.Fatalf("variables %v, missing %v", got.Variables, got.Missing)
	}

	empty, err := NewAgentEnvService(AgentEnvDeps{Store: &aeFakeStore{session: &model.AgentEnvSession{}}, Cipher: aeCipher{}}).SessionEnv(ctx, info)
	if err != nil || empty.Variables == nil || empty.Missing == nil {
		t.Fatalf("no names: %#v, %v", empty, err)
	}

	_, err = NewAgentEnvService(AgentEnvDeps{Store: &aeFakeStore{sessionErr: model.ErrNotFound}, Cipher: aeCipher{}}).SessionEnv(ctx, info)
	if asKey(err) != "agent_env_session_not_found" {
		t.Fatalf("no session: %v", err)
	}
	boom := errors.New("db down")
	if _, err := NewAgentEnvService(AgentEnvDeps{Store: &aeFakeStore{sessionErr: boom}, Cipher: aeCipher{}}).SessionEnv(ctx, info); !errors.Is(err, boom) {
		t.Fatalf("session lookup error: %v", err)
	}
	if _, err := NewAgentEnvService(AgentEnvDeps{Store: &aeFakeStore{session: sess, reachErr: boom}, Cipher: aeCipher{}}).SessionEnv(ctx, info); !errors.Is(err, boom) {
		t.Fatalf("reach error: %v", err)
	}

	bad := &aeFakeStore{session: sess, vars: []model.AgentEnvVar{
		aeVar(model.AgentEnvScopeProject, "ZED", "zed", false),
		{Scope: model.AgentEnvScopeRepository, Name: "CLASH", ValueEnc: "garbled", Secret: true},
	}}
	_, err = NewAgentEnvService(AgentEnvDeps{Store: bad, Cipher: aeCipher{}}).SessionEnv(ctx, info)
	if !errors.Is(err, ErrAgentEnvUndecryptable) || asKey(err) != "agent_env_decrypt_failed" || strings.Contains(err.Error(), "zed") {
		t.Fatalf("undecryptable: %v", err)
	}
}

// TestAgentEnvManage_UnknownScope: a scope no route sends is a programming
// error, a 500, not the caller's 400.
func TestAgentEnvManage_UnknownScope(t *testing.T) {
	store := &aeFakeStore{}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	_, err := NewAgentEnvService(AgentEnvDeps{Store: store, Cipher: aeCipher{}}).List(context.Background(), admin, AgentEnvScopeRef{Scope: "galaxy"})
	if err == nil || errors.Is(err, model.ErrValidation) || !strings.Contains(err.Error(), `"galaxy"`) {
		t.Fatalf("got %v", err)
	}
	if store.calls != 0 {
		t.Fatalf("the store was called %d times", store.calls)
	}
}
