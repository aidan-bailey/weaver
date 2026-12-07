"""Service settings, read once from the environment at startup."""

from collections.abc import Mapping
from dataclasses import dataclass
from typing import Literal

PROVIDERS = ('anthropic', 'openai')

DEFAULT_MODELS = {'anthropic': 'claude-haiku-5-5', 'openai': 'qwen3:8b'}

# Per provider: the openai default (a local 16K-context model) must hold a version plus its
# previous version, so its cap is lower.
DEFAULT_MAX_EPISODE_BYTES = {'anthropic': 32768, 'openai': 12288}


@dataclass(frozen=True)
class Settings:
    token: str
    llm_provider: Literal['anthropic', 'openai']
    llm_model: str
    llm_api_key: str
    llm_base_url: str
    ollama_url: str
    ollama_model: str
    falkordb_host: str
    falkordb_port: int
    max_episode_bytes: int


def load_settings(env: Mapping[str, str]) -> Settings:
    """Build Settings from env, raising ValueError for anything the service cannot run with."""
    token = env.get('GRAPHITI_TOKEN', '')
    if not token:
        raise ValueError('GRAPHITI_TOKEN is required')

    provider = env.get('LLM_PROVIDER') or 'anthropic'
    if provider not in PROVIDERS:
        raise ValueError(f'LLM_PROVIDER must be one of {", ".join(PROVIDERS)}, got {provider!r}')

    api_key = env.get('LLM_API_KEY', '')
    if provider == 'anthropic' and not api_key:
        raise ValueError('LLM_API_KEY is required when LLM_PROVIDER is anthropic')

    return Settings(
        token=token,
        llm_provider=provider,  # type: ignore[arg-type]  # narrowed by the PROVIDERS check
        llm_model=env.get('LLM_MODEL') or DEFAULT_MODELS[provider],
        llm_api_key=api_key,
        llm_base_url=env.get('LLM_BASE_URL') or 'http://ollama:11434/v1',
        ollama_url=env.get('OLLAMA_URL') or 'http://ollama:11434',
        ollama_model=env.get('OLLAMA_MODEL') or 'nomic-embed-text',
        falkordb_host=env.get('FALKORDB_HOST') or 'falkordb',
        falkordb_port=_int(env, 'FALKORDB_PORT', 6379),
        max_episode_bytes=_int(env, 'GRAPHITI_MAX_EPISODE_BYTES', DEFAULT_MAX_EPISODE_BYTES[provider]),
    )


def _int(env: Mapping[str, str], name: str, default: int) -> int:
    raw = env.get(name)
    if not raw:
        return default
    try:
        value = int(raw)
    except ValueError:
        raise ValueError(f'{name} must be an integer, got {raw!r}') from None
    if value <= 0:
        raise ValueError(f'{name} must be positive, got {value}')
    return value
