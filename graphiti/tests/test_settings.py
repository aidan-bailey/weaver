import pytest

from app.settings import load_settings


def test_defaults_anthropic():
    s = load_settings({'GRAPHITI_TOKEN': 't', 'LLM_API_KEY': 'k'})
    assert (s.llm_provider, s.llm_model, s.max_episode_bytes) == ('anthropic', 'claude-haiku-5-5', 32768)


def test_defaults_openai():
    s = load_settings({'GRAPHITI_TOKEN': 't', 'LLM_PROVIDER': 'openai'})
    assert (s.llm_model, s.llm_base_url, s.max_episode_bytes) == ('qwen3:8b', 'http://ollama:11434/v1', 12288)


def test_shared_defaults():
    s = load_settings({'GRAPHITI_TOKEN': 't', 'LLM_API_KEY': 'k'})
    assert (s.ollama_url, s.ollama_model, s.falkordb_host, s.falkordb_port) == (
        'http://ollama:11434',
        'nomic-embed-text',
        'falkordb',
        6379,
    )


def test_overrides():
    s = load_settings(
        {
            'GRAPHITI_TOKEN': 't',
            'LLM_API_KEY': 'k',
            'LLM_MODEL': 'm',
            'FALKORDB_HOST': 'h',
            'FALKORDB_PORT': '7000',
            'GRAPHITI_MAX_EPISODE_BYTES': '100',
        }
    )
    assert (s.llm_model, s.falkordb_host, s.falkordb_port, s.max_episode_bytes) == ('m', 'h', 7000, 100)


@pytest.mark.parametrize(
    'env',
    [
        {},
        {'GRAPHITI_TOKEN': 't'},  # anthropic without a key
        {'GRAPHITI_TOKEN': 't', 'LLM_PROVIDER': 'gemini'},
        {'GRAPHITI_TOKEN': 't', 'LLM_PROVIDER': 'openai', 'FALKORDB_PORT': 'x'},
        {'GRAPHITI_TOKEN': 't', 'LLM_PROVIDER': 'openai', 'GRAPHITI_MAX_EPISODE_BYTES': '0'},
    ],
)
def test_rejects(env):
    with pytest.raises(ValueError):
        load_settings(env)
