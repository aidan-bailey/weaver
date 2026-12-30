package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The text loom gets for a message with files or tags: the person's words, then
// a file block, then the tag block. The words come first because loom cuts a
// turn's text from its end. The web reads the text back
// (web/src/utils/agentMessage.ts), so a change here needs the same change
// there; the fixtures in testdata/agent_message, which both test, show a miss.

const (
	// agentMessageMax is loom's limit for one message, in bytes once trimmed.
	agentMessageMax = 65536
	// agentMessageMaxFiles is how many attachments one message goes with.
	agentMessageMaxFiles = 10
)

const (
	agentFilesStart = "[Weaver attachments: files on %s sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]"
	agentFilesEnd   = "[End attachments]"
	agentTagsPrefix = "Tags: "
)

var errAgentMessageTooLong = model.NewKeyedError(model.ErrValidation, "agent_message_too_long",
	"the message is over "+strconv.Itoa(agentMessageMax)+" bytes with its tags' details and file lines, which count too; remove a tag or shorten the message",
	map[string]string{"max": strconv.Itoa(agentMessageMax)})

// agentMessageFile is one attachment as its line in the file block names it.
type agentMessageFile struct {
	ID          uuid.UUID
	Name        string
	ContentType string
	Size        int64
}

var (
	controlRun = regexp.MustCompile(`[\p{Cc}\p{Zl}\p{Zp}]+`)
	// plainContentType is a content type the reader can tell from the rest of
	// its line: no parenthesis, and no whitespace but the spaces after a ";".
	plainContentType = regexp.MustCompile(`^(?:[^()\s\p{Z}\p{Cc}]|; *)+$`)
)

// line is the file's line in the block. Uploads name and type their files
// freely, so both are made safe to stand in one line.
func (f agentMessageFile) line() string {
	name := controlRun.ReplaceAllString(f.Name, " ")
	if strings.TrimSpace(name) == "" {
		name = "file"
	}
	contentType := f.ContentType
	if !plainContentType.MatchString(contentType) {
		contentType = "application/octet-stream"
	}
	return fmt.Sprintf("- %s (%s, %d bytes) attachment_id %s", name, contentType, f.Size, f.ID)
}

// composeAgentMessage puts the blocks behind the person's words, which stay as
// typed. item is the display ID the files are on. tagBlock is
// AssistantTagService.Render's, "" for none, and tags the tags it returned.
// A text over agentMessageMax is errAgentMessageTooLong.
func composeAgentMessage(said, item string, files []agentMessageFile, tagBlock string, tags []model.AssistantStoredTag) (string, error) {
	var pieces []string
	if strings.TrimSpace(said) != "" {
		pieces = append(pieces, said)
	}
	if len(files) > 0 {
		lines := []string{fmt.Sprintf(agentFilesStart, item)}
		for _, f := range files {
			lines = append(lines, f.line())
		}
		pieces = append(pieces, strings.Join(append(lines, agentFilesEnd), "\n"))
	}
	if tagBlock != "" {
		rest, ok := strings.CutPrefix(tagBlock, tagBlockStart+"\n")
		if !ok {
			return "", errors.New("composing the message: the tag block doesn't open with its marker")
		}
		list, err := json.Marshal(tags)
		if err != nil {
			return "", fmt.Errorf("encoding the message's tags: %w", err)
		}
		// Right after the opening line, so that loom's cut takes the details first.
		pieces = append(pieces, tagBlockStart+"\n"+agentTagsPrefix+string(list)+"\n"+rest)
	}
	text := strings.Join(pieces, "\n\n")
	if len(strings.TrimSpace(text)) > agentMessageMax {
		return "", errAgentMessageTooLong
	}
	return text, nil
}
