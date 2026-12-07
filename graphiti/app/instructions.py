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
