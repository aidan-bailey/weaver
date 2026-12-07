"""Builders for the LLM, embedder and cross-encoder clients graphiti-core calls."""

from types import SimpleNamespace
from typing import Any

from graphiti_core.cross_encoder.client import CrossEncoderClient
from graphiti_core.cross_encoder.openai_reranker_client import OpenAIRerankerClient
from graphiti_core.embedder.client import EmbedderClient
from graphiti_core.embedder.openai import OpenAIEmbedder, OpenAIEmbedderConfig
from graphiti_core.llm_client import LLMClient
from graphiti_core.llm_client.anthropic_client import AnthropicClient
from graphiti_core.llm_client.config import LLMConfig
from graphiti_core.llm_client.openai_generic_client import OpenAIGenericClient
from openai import AsyncOpenAI

from app.settings import Settings

ANTHROPIC_MAX_TOKENS = 16384
OPENAI_MAX_TOKENS = 8192

# nomic-embed-text's vector size; the Dockerfile's EMBEDDING_DIM says the same to graphiti-core.
EMBEDDING_DIM = 768


class LocalModelCompletions:
    """Wraps `chat.completions` with the sampling a local qwen3 needs (the ADEVT-88 spike):
    thinking off, since a thinking model spends its tokens before the JSON, and temperature 0.7
    with a presence penalty, since at temperature 0 it loops until it runs out of tokens."""

    def __init__(self, inner: Any):
        self.inner = inner

    async def create(self, **kw: Any) -> Any:
        kw.setdefault('reasoning_effort', 'none')
        kw['temperature'] = 0.7
        kw.setdefault('top_p', 0.8)
        kw.setdefault('presence_penalty', 1.5)
        return await self.inner.create(**kw)


def build_llm(s: Settings) -> LLMClient:
    """The extraction LLM for `LLM_PROVIDER`. One model serves as main and small model."""
    if s.llm_provider == 'anthropic':
        # max_tokens goes through LLMConfig: the constructor ignores its own max_tokens
        # argument when it is given a config.
        return AnthropicClient(
            config=LLMConfig(
                api_key=s.llm_api_key, model=s.llm_model, small_model=s.llm_model, max_tokens=ANTHROPIC_MAX_TOKENS
            )
        )
    api_key = s.llm_api_key or 'ollama'
    raw = AsyncOpenAI(api_key=api_key, base_url=s.llm_base_url)
    wrapped = SimpleNamespace(chat=SimpleNamespace(completions=LocalModelCompletions(raw.chat.completions)))
    return OpenAIGenericClient(
        config=LLMConfig(api_key=api_key, base_url=s.llm_base_url, model=s.llm_model, small_model=s.llm_model),
        client=wrapped,
        max_tokens=OPENAI_MAX_TOKENS,
    )


def build_embedder(s: Settings) -> EmbedderClient:
    """graphiti-core's OpenAI embedder against Ollama's OpenAI-compatible endpoint."""
    return OpenAIEmbedder(
        OpenAIEmbedderConfig(
            api_key='ollama',
            base_url=f'{s.ollama_url.rstrip("/")}/v1',
            embedding_model=s.ollama_model,
            embedding_dim=EMBEDDING_DIM,
        )
    )


def build_cross_encoder(s: Settings) -> CrossEncoderClient:
    """A reranker pointed at Ollama. Ingestion never calls it; it is here because graphiti-core
    would otherwise build one against api.openai.com, and search (ADEVT-90) can replace it."""
    return OpenAIRerankerClient(config=LLMConfig(api_key='ollama', base_url=f'{s.ollama_url.rstrip("/")}/v1'))
