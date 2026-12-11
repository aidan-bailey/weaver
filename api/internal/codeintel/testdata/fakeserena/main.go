// Command fakeserena stands in for `serena start-mcp-server` in the
// supervisor's tests. It reads fake.json beside its own executable:
//
//	{"tools": [...], "broken_languages": [...], "broken_ls_languages": [...],
//	 "env_dump": "<path>", "start_log": "<path>", "call_log": "<path>",
//	 "call_hang": true, "refuse_paths": [...], "spawn_child": true, "scrub_env": true,
//	 "exit_after_spawn": true, "hang": true, "owner_pid": N, "owner_start": T}
//
// It appends the project's languages, comma-separated, as a line to start_log,
// exits 1 when the project's .serena/project.yml lists a broken language,
// answers every tools/call with an error when it lists a broken_ls_language
// (as Serena does when a language server failed to start: it serves the tool
// list all the same), appends each call's tool name and relative_path to
// call_log, answers a call on a refuse_paths path with an error of its own
// (Serena's refusal of one file, as for a gitignored one) and never answers
// one under call_hang,
// optionally starts a child that ignores SIGTERM in a session of its own (with
// an empty environment under scrub_env, and then exits 1 at once under
// exit_after_spawn, leaving the child an orphan),
// writes its environment to env_dump, and serves initialize, tools/list and tools/call at
// /mcp on the given port. With hang it does none of the serving and just
// sleeps. Every fake process (the child included) exits within a second of the
// owner_pid process being gone (owner_start is its start time, field 22 of
// /proc/<pid>/stat, so a reused pid does not count): the test binary that
// installed the fake, which a kill or a timeout leaves no chance to clean up.
// It imports nothing outside the standard library.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type config struct {
	Tools           []string `json:"tools"`
	BrokenLanguages []string `json:"broken_languages"`
	BrokenLSLangs   []string `json:"broken_ls_languages"`
	CallLog         string   `json:"call_log"`
	CallHang        bool     `json:"call_hang"`
	RefusePaths     []string `json:"refuse_paths"`
	EnvDump         string   `json:"env_dump"`
	StartLog        string   `json:"start_log"`
	SpawnChild      bool     `json:"spawn_child"`
	ScrubEnv        bool     `json:"scrub_env"`
	ExitAfterSpawn  bool     `json:"exit_after_spawn"`
	Hang            bool     `json:"hang"`
	OwnerPID        int      `json:"owner_pid"`
	OwnerStart      string   `json:"owner_start"`
}

const sessionID = "fake-session"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "child" {
		signal.Ignore(syscall.SIGTERM)
		if exe, err := os.Executable(); err == nil {
			if cfg, err := readConfig(exe); err == nil {
				go exitWithOwner(cfg)
			}
		}
		sleepForever()
	}
	if len(os.Args) < 2 || os.Args[1] != "start-mcp-server" {
		fatalf("usage: fakeserena start-mcp-server --transport T --host H --port P --project D --context C")
	}
	flags := map[string]string{}
	for i := 2; i+1 < len(os.Args); i += 2 {
		flags[strings.TrimPrefix(os.Args[i], "--")] = os.Args[i+1]
	}
	for _, k := range []string{"transport", "host", "port", "project", "context"} {
		if flags[k] == "" {
			fatalf("missing --%s", k)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		fatalf("%v", err)
	}
	cfg, err := readConfig(exe)
	if err != nil {
		fatalf("%v", err)
	}
	go exitWithOwner(cfg)

	langs := projectLanguages(filepath.Join(flags["project"], ".serena", "project.yml"))
	if cfg.StartLog != "" {
		f, err := os.OpenFile(cfg.StartLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Fprintln(f, strings.Join(langs, ","))
		f.Close()
	}
	for _, lang := range langs {
		for _, broken := range cfg.BrokenLanguages {
			if lang == broken {
				fatalf("language server %s failed to start", lang)
			}
		}
	}
	if cfg.EnvDump != "" {
		if err := os.WriteFile(cfg.EnvDump, []byte(strings.Join(os.Environ(), "\n")), 0o644); err != nil {
			fatalf("%v", err)
		}
	}
	if cfg.SpawnChild {
		child := exec.Command(exe, "child")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if cfg.ScrubEnv {
			child.Env = []string{}
		}
		if err := child.Start(); err != nil {
			fatalf("%v", err)
		}
		if cfg.ExitAfterSpawn {
			fatalf("exiting after starting a child")
		}
	}
	if cfg.Hang {
		sleepForever()
	}

	ln, err := net.Listen("tcp", net.JoinHostPort(flags["host"], flags["port"]))
	if err != nil {
		fatalf("%v", err)
	}
	mux := http.NewServeMux()
	lsBroken := false
	for _, lang := range langs {
		lsBroken = lsBroken || slices.Contains(cfg.BrokenLSLangs, lang)
	}
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) { serveMCP(w, r, cfg, lsBroken) })
	fatalf("%v", http.Serve(ln, mux))
}

func readConfig(exe string) (config, error) {
	var cfg config
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "fake.json"))
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("fake.json: %w", err)
	}
	return cfg, nil
}

// exitWithOwner exits the process once the owner process is gone.
func exitWithOwner(cfg config) {
	if cfg.OwnerPID == 0 {
		return
	}
	for {
		if startTime(cfg.OwnerPID) != cfg.OwnerStart {
			os.Exit(0)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// startTime is field 22 of /proc/<pid>/stat, or "" when there is no such process.
func startTime(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" {
		return ""
	}
	return fields[19]
}

// sleepForever blocks without tripping the runtime's deadlock detector.
func sleepForever() {
	for {
		time.Sleep(time.Hour)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

// projectLanguages reads the language_servers list of a project.yml without a
// YAML library: the "- name" lines that follow the key.
func projectLanguages(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var langs []string
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "language_servers:"):
			in = true
		case in && strings.HasPrefix(trimmed, "- "):
			langs = append(langs, strings.Trim(strings.TrimPrefix(trimmed, "- "), `"'`))
		case in && trimmed != "":
			in = false
		}
	}
	return langs
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Name      string `json:"name"`
		Arguments struct {
			RelativePath string `json:"relative_path"`
		} `json:"arguments"`
	} `json:"params"`
}

func serveMCP(w http.ResponseWriter, r *http.Request, cfg config, lsBroken bool) {
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != sessionID {
		http.Error(w, "missing session", http.StatusBadRequest)
		return
	}
	var result any
	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", sessionID)
		result = map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "fakeserena", "version": "1"},
		}
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "tools/list":
		tools := []map[string]any{}
		for _, name := range cfg.Tools {
			tools = append(tools, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}})
		}
		result = map[string]any{"tools": tools}
	case "tools/call":
		if cfg.CallLog != "" {
			f, err := os.OpenFile(cfg.CallLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err == nil {
				fmt.Fprintf(f, "%s %s\n", req.Params.Name, req.Params.Arguments.RelativePath)
				f.Close()
			}
		}
		if cfg.CallHang {
			<-r.Context().Done()
			return
		}
		text, isError := "{}", false
		if slices.Contains(cfg.RefusePaths, req.Params.Arguments.RelativePath) {
			text, isError = "Error executing tool "+req.Params.Name+": ValueError: Cannot extract symbols from file "+req.Params.Arguments.RelativePath+". Active language servers: ['go']", true
		} else if lsBroken {
			text, isError = "Error executing tool "+req.Params.Name+": Exception: The language server manager is not initialized, indicating a problem during project initialisation.\nFailed to start 1 language server(s):\npython: [Errno 13] Permission denied", true
		}
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
	default:
		http.Error(w, "unknown method", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}
