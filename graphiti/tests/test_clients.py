import dataclasses

from graphiti_core.embedder.openai import OpenAIEmbedder
from graphiti_core.llm_client.anthropic_client import AnthropicClient
from graphiti_core.llm_client.openai_generic_client import OpenAIGenericClient

from app.clients import LocalModelCompletions, build_embedder, build_llm


def test_anthropic_llm(settings):
    llm = build_llm(dataclasses.replace(settings, llm_model='claude-haiku-5-5'))
    assert isinstance(llm, AnthropicClient)
    assert (llm.model, llm.small_model, llm.max_tokens) == ('claude-haiku-5-5', 'claude-haiku-5-5', 16384)
    assert llm.config.api_key == 'k'


def test_openai_llm(settings):
    s = dataclasses.replace(
        settings, llm_provider='openai', llm_model='qwen3:8b', llm_api_key='', llm_base_url='http://ollama:11434/v1'
    )
    llm = build_llm(s)
    assert isinstance(llm, OpenAIGenericClient)
    assert (llm.model, llm.small_model, llm.max_tokens) == ('qwen3:8b', 'qwen3:8b', 8192)
    assert (llm.config.api_key, llm.config.base_url) == ('ollama', 'http://ollama:11434/v1')
    assert isinstance(llm.client.chat.completions, LocalModelCompletions)


async def test_local_model_sampling():
    class Inner:
        async def create(self, **kw):
            self.kw = kw
            return 'resp'

    inner = Inner()
    assert await LocalModelCompletions(inner).create(model='m', temperature=0) == 'resp'
    assert inner.kw == {
        'model': 'm',
        'reasoning_effort': 'none',
        'temperature': 0.7,
        'top_p': 0.8,
        'presence_penalty': 1.5,
    }


def test_embedder(settings):
    emb = build_embedder(dataclasses.replace(settings, ollama_url='http://ollama:11434/', ollama_model='nomic-embed-text'))
    assert isinstance(emb, OpenAIEmbedder)
    assert (emb.config.base_url, emb.config.embedding_model, emb.config.embedding_dim) == (
        'http://ollama:11434/v1',
        'nomic-embed-text',
        768,
    )
