"""The graph store: the only module that talks to FalkorDB and the embedder."""

import asyncio
import logging
import re
from datetime import datetime

import httpx
from falkordb.asyncio import FalkorDB
from graphiti_core import Graphiti
from graphiti_core.cross_encoder.client import CrossEncoderClient
from graphiti_core.driver.falkordb_driver import FalkorDriver
from graphiti_core.edges import EntityEdge
from graphiti_core.embedder.client import EmbedderClient
from graphiti_core.errors import NodeNotFoundError
from graphiti_core.llm_client import LLMClient
from graphiti_core.nodes import EntityNode, EpisodicNode, EpisodeType
from pydantic import BaseModel
from redis.exceptions import ResponseError

from app.instructions import EXTRACTION_INSTRUCTIONS
from app.settings import Settings

log = logging.getLogger(__name__)

# One FalkorDB graph per source repository: repo_<uuid hex>.
GROUP_RE = re.compile(r'^repo_[0-9a-f]{32}$')

# The health probe's embedding call, which only ever runs against a model already loaded.
EMBED_TIMEOUT_SECONDS = 5.0
# The warm-up's embedding call, which waits out Ollama loading the model (about 18s cold on a GPU).
# Ollama cancels a load whose request disconnects, so a call that gives up sooner never loads it.
WARM_TIMEOUT_SECONDS = 120.0
# The pause between warm-up attempts while Ollama is down or the model is not pulled yet.
WARM_RETRY_SECONDS = 5.0


class IngestBody(BaseModel):
    version_id: str
    path: str
    content: str
    author: str
    agent: str | None = None
    loom_session: str | None = None
    reference_time: datetime
    previous_episode_id: str | None = None


class EntityOut(BaseModel):
    uuid: str
    name: str


class EdgeOut(BaseModel):
    uuid: str
    fact: str
    name: str
    source: EntityOut
    target: EntityOut
    valid_at: datetime | None
    invalid_at: datetime | None
    expired_at: datetime | None
    episodes: list[str]


class IngestOut(BaseModel):
    episode_id: str
    edges: list[EdgeOut]


class UpdatedEdge(BaseModel):
    uuid: str
    episodes: list[str]


class RemoveOut(BaseModel):
    deleted_edges: list[str]
    updated_edges: list[UpdatedEdge]


class TooLarge(Exception):
    """The episode's content is over `max_episode_bytes`."""


def check_episode_size(settings: Settings, body: IngestBody) -> None:
    """Raise TooLarge for content over the cap, counted in UTF-8 bytes."""
    if len(body.content.encode()) > settings.max_episode_bytes:
        raise TooLarge()


class GraphStore:
    def __init__(
        self,
        settings: Settings,
        http: httpx.AsyncClient | None = None,
        *,
        llm: LLMClient | None = None,
        embedder: EmbedderClient | None = None,
        cross_encoder: CrossEncoderClient | None = None,
    ):
        """`llm`, `embedder` and `cross_encoder` are needed only by ingest and remove."""
        self._settings = settings
        self._db: FalkorDB | None = None
        self._db_lock = asyncio.Lock()
        self._http = http or httpx.AsyncClient(timeout=EMBED_TIMEOUT_SECONDS)
        self._llm = llm
        self._embedder = embedder
        self._cross_encoder = cross_encoder
        # Whether the embedding model is loaded, and the background task loading it.
        self._embedder_warm = False
        self._warm_task: asyncio.Task[None] | None = None
        # Per group: a Graphiti bound to the group's graph, whether this process has built the
        # graph's indices, and a lock that keeps the group's writes in sequence, as graphiti-core
        # requires of add_episode.
        self._graphitis: dict[str, Graphiti] = {}
        self._indexed: set[str] = set()
        self._group_locks: dict[str, asyncio.Lock] = {}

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
        if self._warm_task is not None:
            self._warm_task.cancel()
            try:
                await self._warm_task
            except asyncio.CancelledError:
                pass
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
        """Delete the group's graph. A group with no graph is already dropped, not an error.
        The group's next ingest builds its indices again."""
        async with self._group_lock(group):
            try:
                await (await self._client()).select_graph(group).delete()
            except ResponseError as e:
                if 'empty key' not in str(e).lower():
                    raise
            finally:
                self._indexed.discard(group)

    async def ingest(self, group: str, body: IngestBody) -> IngestOut:
        """Ingest one memory-file version as an episode named by its version ID."""
        check_episode_size(self._settings, body)
        async with self._group_lock(group):
            graphiti = await self._graphiti(group)
            if group not in self._indexed:
                await graphiti.build_indices_and_constraints()
                self._indexed.add(group)

            # A retry after a lost response finds the first attempt's episode: remove it, so the
            # graph never holds two episodes for one version.
            for stale in await self._episodes_named(graphiti, group, body.version_id):
                await graphiti.remove_episode(stale, group_id=group)

            # graphiti-core fails the whole call when a previous episode is missing, and every
            # retry would fail the same way, so a previous episode the graph has lost (a reset
            # volume, a removal outside Weaver) only costs this episode its context.
            previous = await self._existing_episode(graphiti, group, body.previous_episode_id)
            if body.previous_episode_id and previous is None:
                log.warning(
                    'group %s has no previous episode %s; ingesting version %s without it',
                    group,
                    body.previous_episode_id,
                    body.version_id,
                )

            res = await graphiti.add_episode(
                group_id=group,
                name=body.version_id,
                episode_body=body.content,
                source=EpisodeType.text,
                source_description=(
                    f'Claude Code memory topic file {body.path} '
                    f'(author {body.author}, agent {body.agent}, loom session {body.loom_session})'
                ),
                reference_time=body.reference_time,
                custom_extraction_instructions=EXTRACTION_INSTRUCTIONS,
                # Never None, which means graphiti-core's default: the group's last three
                # episodes, here unrelated files.
                previous_episode_uuids=[previous] if previous else [],
            )
            nodes = await self._nodes_by_uuid(graphiti, group, res.nodes, res.edges)
            return IngestOut(episode_id=res.episode.uuid, edges=[_edge_out(e, nodes) for e in res.edges])

    async def remove(self, group: str, episode_id: str) -> RemoveOut:
        """Remove an episode. Its facts lose it as a source, and those left with no source are
        deleted. Raises NodeNotFoundError for an episode the group doesn't have."""
        async with self._group_lock(group):
            # Without this check a lookup in a dropped group's graph would create it again.
            if group not in await (await self._client()).list_graphs():
                raise NodeNotFoundError(episode_id)
            graphiti = await self._graphiti(group)
            episode = await EpisodicNode.get_by_uuid(graphiti.driver, episode_id, group_id=group)
            edges = await EntityEdge.get_by_uuids(graphiti.driver, episode.entity_edges, group_id=group)

            # The partition remove_episode makes (graphiti-core 0.32.1, graphiti.py:2697-2706),
            # which it doesn't return.
            deleted: list[str] = []
            updated: list[UpdatedEdge] = []
            for edge in edges:
                if episode.uuid not in edge.episodes:
                    continue
                remaining = [e for e in edge.episodes if e != episode.uuid]
                if remaining:
                    updated.append(UpdatedEdge(uuid=edge.uuid, episodes=remaining))
                else:
                    deleted.append(edge.uuid)

            await graphiti.remove_episode(episode_id, group_id=group)
            return RemoveOut(deleted_edges=deleted, updated_edges=updated)

    def _group_lock(self, group: str) -> asyncio.Lock:
        return self._group_locks.setdefault(group, asyncio.Lock())

    async def _graphiti(self, group: str) -> Graphiti:
        """A Graphiti whose driver's database is the group's graph, so graphiti-core never clones
        a driver per call. The driver is built off the event loop: in a running loop its
        constructor starts a background index build that nothing awaits, which could recreate a
        graph that drop_group has just deleted. ingest builds the indices itself, in sequence."""
        if group not in self._graphitis:
            if self._llm is None or self._embedder is None or self._cross_encoder is None:
                raise RuntimeError('GraphStore needs llm, embedder and cross_encoder to ingest or remove')
            db = await self._client()
            driver = await asyncio.to_thread(FalkorDriver, falkor_db=db, database=group)
            self._graphitis[group] = Graphiti(
                llm_client=self._llm,
                embedder=self._embedder,
                cross_encoder=self._cross_encoder,
                graph_driver=driver,
            )
        return self._graphitis[group]

    @staticmethod
    async def _existing_episode(graphiti: Graphiti, group: str, episode_id: str | None) -> str | None:
        """`episode_id` if the group's graph holds that episode, else None."""
        if not episode_id:
            return None
        records, _, _ = await graphiti.driver.execute_query(
            'MATCH (e:Episodic {group_id: $group_id, uuid: $uuid}) RETURN e.uuid AS uuid',
            group_id=group,
            uuid=episode_id,
        )
        return episode_id if records else None

    @staticmethod
    async def _episodes_named(graphiti: Graphiti, group: str, name: str) -> list[str]:
        records, _, _ = await graphiti.driver.execute_query(
            'MATCH (e:Episodic {group_id: $group_id, name: $name}) RETURN e.uuid AS uuid',
            group_id=group,
            name=name,
        )
        return [r['uuid'] for r in records]

    @staticmethod
    async def _nodes_by_uuid(
        graphiti: Graphiti, group: str, nodes: list[EntityNode], edges: list[EntityEdge]
    ) -> dict[str, EntityNode]:
        """The endpoints of `edges`. An edge this episode invalidated can join entities the
        episode never mentioned, so those are read from the graph."""
        by_uuid = {n.uuid: n for n in nodes}
        missing = {u for e in edges for u in (e.source_node_uuid, e.target_node_uuid)} - by_uuid.keys()
        if missing:
            for n in await EntityNode.get_by_uuids(graphiti.driver, sorted(missing), group_id=group):
                by_uuid[n.uuid] = n
        return by_uuid

    async def _ping_falkordb(self) -> bool:
        try:
            return bool(await (await self._client()).connection.ping())
        except Exception:
            return False

    def start_warming(self) -> None:
        """Load the embedding model in the background, unless a warm-up is already running."""
        if self._warm_task is None or self._warm_task.done():
            self._warm_task = asyncio.create_task(self.warm_embedder())

    async def warm_embedder(self) -> None:
        """Embed until Ollama answers, each call waiting long enough for the model to load."""
        warned = False
        while not await self._embed('warm', WARM_TIMEOUT_SECONDS):
            if not warned:
                log.warning('embedding model %s not loaded yet; retrying', self._settings.ollama_model)
                warned = True
            await asyncio.sleep(WARM_RETRY_SECONDS)
        self._embedder_warm = True

    async def _ping_embedder(self) -> bool:
        """A short embedding call, made only once the model is loaded: a cold one would start a load
        and cancel it at the timeout, every time. A failure means the model is gone (Ollama
        restarted, or unloaded it), so it goes back to warming."""
        if self._embedder_warm and await self._embed('ping', EMBED_TIMEOUT_SECONDS):
            return True
        self._embedder_warm = False
        self.start_warming()
        return False

    async def _embed(self, text: str, timeout: float) -> bool:
        """One embedding call to Ollama's OpenAI-compatible endpoint."""
        try:
            resp = await self._http.post(
                f'{self._settings.ollama_url.rstrip("/")}/v1/embeddings',
                json={'model': self._settings.ollama_model, 'input': text},
                timeout=timeout,
            )
            return resp.status_code == 200 and bool(resp.json().get('data'))
        except Exception:
            return False

    def _llm_configured(self) -> bool:
        s = self._settings
        if s.llm_provider == 'anthropic':
            return bool(s.llm_api_key)
        return bool(s.llm_base_url)


def _edge_out(edge: EntityEdge, nodes: dict[str, EntityNode]) -> EdgeOut:
    def entity(uuid: str) -> EntityOut:
        node = nodes.get(uuid)
        return EntityOut(uuid=uuid, name=node.name if node else '')

    return EdgeOut(
        uuid=edge.uuid,
        fact=edge.fact,
        name=edge.name,
        source=entity(edge.source_node_uuid),
        target=entity(edge.target_node_uuid),
        valid_at=edge.valid_at,
        invalid_at=edge.invalid_at,
        expired_at=edge.expired_at,
        episodes=list(edge.episodes),
    )
