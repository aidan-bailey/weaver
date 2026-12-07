import os

import pytest

from app.settings import Settings, load_settings

TOKEN = 't'


@pytest.fixture
def settings() -> Settings:
    return load_settings(
        {
            'GRAPHITI_TOKEN': TOKEN,
            'LLM_API_KEY': 'k',
            'FALKORDB_HOST': os.environ.get('FALKORDB_HOST', 'localhost'),
            # Nothing listens here: an embedder probe in a test must fail fast, not reach a real Ollama.
            'OLLAMA_URL': 'http://127.0.0.1:9',
        }
    )
