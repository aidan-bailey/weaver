"""Drafting memory-file edits that remove or correct the facts the graph found invalid or duplicated."""

from typing import Literal

from graphiti_core.llm_client import LLMClient
from graphiti_core.prompts.models import Message
from pydantic import BaseModel

from app.instructions import DRAFT_SYSTEM_PROMPT


class DraftFile(BaseModel):
    path: str
    content: str


class IssueFact(BaseModel):
    fact: str
    replaced_by: list[str]


class Issue(BaseModel):
    kind: Literal['invalid', 'duplicate']
    facts: list[IssueFact]


class DraftBody(BaseModel):
    files: list[DraftFile]
    issues: list[Issue]


class DraftOut(BaseModel):
    files: list[DraftFile]
    reason: str


def draft_prompt(body: DraftBody) -> str:
    parts = ['Files:']
    for f in body.files:
        parts.append(f'<FILE path="{f.path}">\n{f.content}\n</FILE>')
    parts.append('Issues:')
    for issue in body.issues:
        for f in issue.facts:
            replaced_by = '; '.join(f.replaced_by) if f.replaced_by else '(none)'
            parts.append(f'- {issue.kind}: {f.fact}\n  replaced by: {replaced_by}')
    return '\n'.join(parts)


async def draft_proposal(llm: LLMClient, body: DraftBody) -> DraftOut:
    """Asks the model for the edits. It does no validation: the Go API checks what comes back."""
    messages = [
        Message(role='system', content=DRAFT_SYSTEM_PROMPT),
        Message(role='user', content=draft_prompt(body)),
    ]
    return DraftOut.model_validate(await llm.generate_response(messages, response_model=DraftOut))
