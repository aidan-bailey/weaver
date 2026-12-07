"""The prompt text the service adds to graphiti-core's own prompts."""

# Added to graphiti-core's entity and edge extraction prompts for every episode. Each episode
# is one Claude Code memory topic file, so the instructions name what such a file holds.
EXTRACTION_INSTRUCTIONS = (
    'The text is one Claude Code memory topic file: notes an AI coding agent keeps about a '
    'software repository and the person it works for. Refer to that person as the entity "User" '
    '(they may be called the user or the owner). Extract every rule, correction, preference and '
    'decision the file states as a fact, for example User PREFERS committing after each change, '
    'or loom job --lock HAS_STATUS not pushed. Extract project state (what is built, merged, pushed, '
    'live) as facts about the feature. The file may open with YAML frontmatter: ignore every '
    'frontmatter key other than name and description, such as originSessionId, metadata and type. '
    'Ignore [[wiki-links]] to other files.'
)

# The system prompt for drafting memory-file edits that remove or correct facts the graph
# found invalid or duplicated. Go validates what comes back, so the prompt asks for edits
# the validation will accept: same files, frontmatter and name kept.
DRAFT_SYSTEM_PROMPT = (
    'You maintain Claude Code memory topic files: notes an AI coding agent keeps about a software '
    'repository and the person it works for. You are given the full content of some files and a list '
    'of facts the files state that are invalid (contradicted by a newer fact) or duplicated (stated '
    'again elsewhere), each with the facts that replace it. Make the smallest edit that removes or '
    'corrects each listed fact: change or delete only the lines that state it, and leave every other '
    'line as it is. Keep the YAML frontmatter and its name unchanged. Keep each file\'s voice and '
    'formatting. Return, in files, the complete new content of each file you change, and nothing for '
    'a file you leave alone. Return files empty when nothing should change. Say in reason, in one or '
    'two sentences, what you changed and why.'
)
