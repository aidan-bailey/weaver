"""The graph store: the only module that talks to FalkorDB and the embedder."""

import asyncio
import re

import httpx
from falkordb.asyncio import FalkorDB
from redis.exceptions import ResponseError

from app.settings import Settings

# One FalkorDB graph per source repository: repo_<uuid hex>.
GROUP_RE = re.compile(r'^repo_[0-9a-f]{32}$')

EMBED_TIMEOUT_SECONDS = 5.0


class GraphStore:
    def __init__(self, settings: Settings, http: httpx.AsyncClient | None = None):
        self._settings = settings
        self._db: FalkorDB | None = None
        self._db_lock = asyncio.Lock()
        self._http = http or httpx.AsyncClient(timeout=EMBED_TIMEOUT_SECONDS)

    async def _client(self) -> FalkorDB:
        """The FalkorDB client, made on first use. Its constructor probes the server with a blocking
        call and raises when it is down, so building it in __init__ would stop the service from
        starting and from reporting that FalkorDB is down."""
        async with self._db_lock:
            if self._db is None:
                self._db = await asyncio.to_thread(
                    FalkorDB, host=self._settings.falkordb_host, port=self._settings.falkordb_port
                )
            return self._db

    async def aclose(self) -> None:
        if self._db is not None:
            await self._db.aclose()
        await self._http.aclose()

    async def health(self) -> dict[str, bool]:
        """Probe the dependencies. Never calls the LLM: it only reports whether one is configured."""
        falkordb = await self._ping_falkordb()
        embedder = await self._ping_embedder()
        llm = self._llm_configured()
        return {'ok': falkordb and embedder and llm, 'falkordb': falkordb, 'embedder': embedder, 'llm': llm}

    async def list_groups(self) -> list[str]:
        graphs = await (await self._client()).list_graphs()
        return sorted(g for g in graphs if GROUP_RE.match(g))

    async def drop_group(self, group: str) -> None:
        """Delete the group's graph. A group with no graph is already dropped, not an error."""
        try:
            await (await self._client()).select_graph(group).delete()
        except ResponseError as e:
            if 'empty key' not in str(e).lower():
                raise

    async def _ping_falkordb(self) -> bool:
        try:
            return bool(await (await self._client()).connection.ping())
        except Exception:
            return False

    async def _ping_embedder(self) -> bool:
        """One embedding call to Ollama's OpenAI-compatible endpoint."""
        try:
            resp = await self._http.post(
                f'{self._settings.ollama_url.rstrip("/")}/v1/embeddings',
                json={'model': self._settings.ollama_model, 'input': 'ping'},
            )
            return resp.status_code == 200 and bool(resp.json().get('data'))
        except Exception:
            return False

    def _llm_configured(self) -> bool:
        s = self._settings
        if s.llm_provider == 'anthropic':
            return bool(s.llm_api_key)
        return bool(s.llm_base_url)
