"""Stand-ins for the LLM and the embedder, so tests never reach a model."""

import copy
import hashlib
import re
from collections.abc import Callable, Iterable
from typing import Any

from graphiti_core.embedder.client import EmbedderClient
from graphiti_core.llm_client import LLMClient
from graphiti_core.llm_client.config import DEFAULT_MAX_TOKENS, LLMConfig, ModelSize
from graphiti_core.prompts.models import Message
from pydantic import BaseModel

EMBEDDING_DIM = 768

# A reply is a canned dict, or a function of the prompt (every message's text) returning one.
Reply = dict[str, Any] | Callable[[str], dict[str, Any]]

# What graphiti-core 0.32.1's add_episode gets when a test scripts nothing else: no entities
# and no facts extracted, no duplicates, no contradictions, no dates and no summary changes.
# Summary and SummaryDescription serve communities, which ingest never builds.
DEFAULT_REPLIES: dict[str, Reply] = {
    'ExtractedEntities': {'extracted_entities': []},
    'ExtractedEdges': {'edges': []},
    'NodeResolutions': {'entity_resolutions': []},
    'EdgeDuplicate': {'duplicate_facts': [], 'contradicted_facts': []},
    'EdgeTimestamps': {'valid_at': None, 'invalid_at': None},
    'BatchEdgeTimestamps': {'timestamps': []},
    'SummarizedEntities': {'summaries': []},
    'Summary': {'summary': ''},
    'SummaryDescription': {'description': ''},
}


class FakeLLM(LLMClient):
    """Answers each call by its response model's class name, from `replies` over DEFAULT_REPLIES.
    A response model with no reply fails the call, so a new graphiti-core call shows up."""

    def __init__(self, replies: dict[str, Reply] | None = None):
        super().__init__(LLMConfig(api_key='fake', model='fake', small_model='fake'))
        self.replies = {**DEFAULT_REPLIES, **(replies or {})}
        self.calls: list[str] = []

    async def _generate_response(
        self,
        messages: list[Message],
        response_model: type[BaseModel] | None = None,
        max_tokens: int = DEFAULT_MAX_TOKENS,
        model_size: ModelSize = ModelSize.medium,
        *,
        model: str | None = None,
    ) -> dict[str, Any]:
        name = response_model.__name__ if response_model else 'None'
        self.calls.append(name)
        if name not in self.replies:
            raise AssertionError(f'FakeLLM has no reply for response model {name}')
        reply = self.replies[name]
        if callable(reply):
            return reply('\n'.join(m.content for m in messages))
        return copy.deepcopy(reply)


# A fact as a test writes it: (source entity, relation, target entity, fact text).
Fact = tuple[str, str, str, str]

# The episode text in graphiti-core's entity prompt (<TEXT>) and edge prompt (<CURRENT_MESSAGE>).
_CURRENT_TEXT = re.compile(r'<(TEXT|CURRENT_MESSAGE)>\n(.*?)\n</\1>', re.DOTALL)


def scripted_extraction(facts_by_content: dict[str, list[Fact]]) -> dict[str, Reply]:
    """Replies that extract `facts_by_content[content]` from an episode whose text is `content`:
    its entities for the entity prompt, its facts for the edge prompt. The same fact text
    between the same entities in two episodes resolves to one edge with both as sources."""

    def facts_for(prompt: str) -> list[Fact]:
        m = _CURRENT_TEXT.search(prompt)
        if m is None or m.group(2) not in facts_by_content:
            raise AssertionError(f'FakeLLM has no script for the episode in: {prompt[:300]!r}')
        return facts_by_content[m.group(2)]

    def entities(prompt: str) -> dict[str, Any]:
        names = list(dict.fromkeys(n for s, _, t, _ in facts_for(prompt) for n in (s, t)))
        return {'extracted_entities': [{'name': n, 'entity_type_id': 0} for n in names]}

    def edges(prompt: str) -> dict[str, Any]:
        return {
            'edges': [
                {'source_entity_name': s, 'relation_type': r, 'target_entity_name': t, 'fact': f}
                for s, r, t, f in facts_for(prompt)
            ]
        }

    return {'ExtractedEntities': entities, 'ExtractedEdges': edges}


class FakeEmbedder(EmbedderClient):
    """A deterministic vector per text, from its sha256: equal texts embed equally, and
    different texts land far enough apart that none is a semantic match for another."""

    async def create(self, input_data: str | list[str] | Iterable[int] | Iterable[Iterable[int]]) -> list[float]:
        text = input_data if isinstance(input_data, str) else str(list(input_data)[0])
        return vector(text)

    async def create_batch(self, input_data_list: list[str]) -> list[list[float]]:
        return [vector(t) for t in input_data_list]


def vector(text: str) -> list[float]:
    out: list[float] = []
    block = hashlib.sha256(text.encode()).digest()
    while len(out) < EMBEDDING_DIM:
        out.extend((b - 127.5) / 127.5 for b in block)
        block = hashlib.sha256(block).digest()
    return out[:EMBEDDING_DIM]
