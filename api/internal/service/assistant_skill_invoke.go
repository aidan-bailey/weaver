package service

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantSkills is the skill lookup Send and the in-effect endpoint use
// (*AssistantSkillService).
type AssistantSkills interface {
	Find(ctx context.Context, info *model.AuthInfo, namespace, projectKey string, personal bool, name string) (*model.AssistantSkill, error)
	InEffect(ctx context.Context, info *model.AuthInfo, namespace, projectKey string) (*model.AssistantSkillsInEffect, error)
}

var _ AssistantSkills = (*AssistantSkillService)(nil)

// skillTokenPattern matches a leading "/token" that ends at whitespace or at
// the end of the text: "/etc/hosts" and "/new-item," are plain text.
var skillTokenPattern = regexp.MustCompile(`^/([A-Za-z0-9:-]+)(?:\s|$)`)

// skillPersonalPrefix marks a personal skill: /me:name.
const skillPersonalPrefix = "me:"

// skillInvocation is a message that starts with a slash command.
type skillInvocation struct {
	Token    string // as typed, without the slash
	Personal bool
	Name     string
	Request  string // the rest of the message, without the whitespace after the token
}

// parseSkillInvocation reads a leading /name or /me:name. It reports false
// for text that is not a slash command.
func parseSkillInvocation(text string) (skillInvocation, bool) {
	m := skillTokenPattern.FindStringSubmatch(text)
	if m == nil {
		return skillInvocation{}, false
	}
	token := m[1]
	inv := skillInvocation{Token: token, Name: token}
	if rest, ok := strings.CutPrefix(token, skillPersonalPrefix); ok {
		inv.Personal, inv.Name = true, rest
	}
	inv.Request = strings.TrimLeft(text[1+len(token):], " \t\r\n\f\v")
	return inv, true
}

// skillBlock renders the instructions block that leads a turn.
func skillBlock(s *model.AssistantSkill) string {
	return "<skill name=\"" + s.Name + "\" scope=\"" + s.Scope + "\" version=\"" + strconv.Itoa(s.Version) + "\">\n" +
		s.Body + "\n</skill>"
}

// joinTurn joins the non-empty parts with a blank line.
func joinTurn(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

func errAssistantSkillUnknown(token string) error {
	return model.NewKeyedError(model.ErrValidation, "assistant_skill_unknown",
		"no skill named /"+token+" is available here", map[string]string{"name": "/" + token})
}
