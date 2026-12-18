"""Runs against the compose `falkordb` service (graphiti/docker-compose.test.yml)."""

import asyncio
import dataclasses
import uuid
from datetime import UTC, datetime

import httpx
import pytest
from falkordb.asyncio import FalkorDB
from graphiti_core import Graphiti
from graphiti_core.errors import NodeNotFoundError
from graphiti_core.graphiti import AddEpisodeResults
from graphiti_core.nodes import EpisodicNode, EpisodeType

from app import graph
from app.clients import build_cross_encoder
from app.graph import GraphStore, IngestBody, TooLarge
from tests.fakes import FakeEmbedder, FakeLLM, scripted_extraction

PREFERS = ('User', 'PREFERS', 'small commits', 'User prefers small commits')
RUNS_TESTS = ('User', 'RUNS_TESTS_WITH', 'loom', 'User runs tests through loom')
DRINKS = ('User', 'DRINKS', 'rooibos tea', 'User drinks rooibos tea')

DEFAULT_CONTENT = '- User prefers small commits'
A_CONTENT = '- User prefers small commits\n- User runs tests through loom'
B_CONTENT = '- User prefers small commits\n- User drinks rooibos tea'

# What the fake LLM extracts from each episode text the tests ingest.
SCRIPT = {
    DEFAULT_CONTENT: [PREFERS],
    A_CONTENT: [PREFERS, RUNS_TESTS],
    B_CONTENT: [PREFERS, DRINKS],
}


def new_group() -> str:
    return 'repo_' + uuid.uuid4().hex


def embeddings_ok(request: httpx.Request) -> httpx.Response:
    assert request.url.path == '/v1/embeddings'
    return httpx.Response(200, json={'data': [{'embedding': [0.1]}]})


def body(version_id: str = 'v1', content: str = DEFAULT_CONTENT, previous_episode_id: str | None = None) -> IngestBody:
    return IngestBody(
        version_id=version_id,
        path='feedback-commits.md',
        content=content,
        author='claude',
        agent='impl',
        loom_session='s1',
        reference_time=datetime(2026, 12, 7, tzinfo=UTC),
        previous_episode_id=previous_episode_id,
    )


@pytest.fixture
def llm() -> FakeLLM:
    return FakeLLM(scripted_extraction(SCRIPT))


@pytest.fixture
async def store(settings, llm):
    s = GraphStore(settings, llm=llm, embedder=FakeEmbedder(), cross_encoder=build_cross_encoder(settings))
    yield s
    await s.aclose()


@pytest.fixture
async def db(settings):
    d = FalkorDB(host=settings.falkordb_host, port=settings.falkordb_port)
    yield d
    await d.aclose()


@pytest.fixture
async def G(db):
    """A fresh group, whose graph is deleted after the test."""
    group = new_group()
    yield group
    if group in await db.list_graphs():
        await db.select_graph(group).delete()


@pytest.fixture
def spy_add_episode(monkeypatch):
    """Replaces Graphiti.add_episode with one that records its arguments and adds nothing."""

    class Spy:
        kwargs: dict = {}

    async def fake_add_episode(self, **kwargs):
        Spy.kwargs = kwargs
        episode = EpisodicNode(
            name=kwargs['name'],
            group_id=kwargs['group_id'],
            source=EpisodeType.text,
            source_description=kwargs['source_description'],
            content=kwargs['episode_body'],
            valid_at=kwargs['reference_time'],
        )
        return AddEpisodeResults(
            episode=episode, episodic_edges=[], nodes=[], edges=[], communities=[], community_edges=[]
        )

    monkeypatch.setattr(Graphiti, 'add_episode', fake_add_episode)
    return Spy


async def episode_names(db, group: str) -> list[str]:
    res = await db.select_graph(group).query('MATCH (e:Episodic) RETURN e.name ORDER BY e.name')
    return [row[0] for row in res.result_set]


def edge_with_fact(edges, fact: str):
    [edge] = [e for e in edges if e.fact == fact]
    return edge


async def test_ingest_returns_episode_and_edges(store, G):
    out = await store.ingest(G, body(version_id='v1', content='- User prefers small commits'))
    assert out.episode_id and out.edges
    assert all(out.episode_id in e.episodes for e in out.edges)
    edge = edge_with_fact(out.edges, PREFERS[3])
    assert (edge.name, edge.source.name, edge.target.name) == ('PREFERS', 'User', 'small commits')
    assert edge.source.uuid and edge.target.uuid
    assert (edge.invalid_at, edge.expired_at) == (None, None)


async def test_ingest_passes_version_and_source(store, G, spy_add_episode):
    await store.ingest(G, body(version_id='v9'))
    kw = spy_add_episode.kwargs
    assert (kw['group_id'], kw['name'], kw['episode_body'], kw['source']) == (G, 'v9', DEFAULT_CONTENT, EpisodeType.text)
    assert kw['source_description'] == (
        'Claude Code memory topic file feedback-commits.md (author claude, agent impl, loom session s1)'
    )
    assert kw['reference_time'] == datetime(2026, 12, 7, tzinfo=UTC)
    assert 'Claude Code memory topic file' in kw['custom_extraction_instructions']


async def test_retry_with_same_version_replaces_episode(store, db, G):
    a = await store.ingest(G, body(version_id='v1'))
    b = await store.ingest(G, body(version_id='v1'))
    assert await episode_names(db, G) == ['v1']  # one episode, not two
    assert a.episode_id != b.episode_id


async def test_previous_episode_is_only_context(store, db, G, spy_add_episode):
    await db.select_graph(G).query(f'CREATE (:Episodic {{uuid: "E1", group_id: "{G}", name: "v1"}})')
    await store.ingest(G, body(version_id='v2', previous_episode_id='E1'))
    assert spy_add_episode.kwargs['previous_episode_uuids'] == ['E1']
    await store.ingest(G, body(version_id='v3', previous_episode_id=None))
    assert spy_add_episode.kwargs['previous_episode_uuids'] == []


async def test_missing_previous_episode_is_dropped(store, G, spy_add_episode):
    await store.ingest(G, body(version_id='v2', previous_episode_id='E-gone'))
    assert spy_add_episode.kwargs['previous_episode_uuids'] == []  # never None: no default context


async def test_ingest_with_missing_previous_episode_succeeds(store, G, caplog):
    out = await store.ingest(G, body(version_id='v2', previous_episode_id=str(uuid.uuid4())))
    assert out.episode_id and out.edges
    assert any('has no previous episode' in r.getMessage() for r in caplog.records)


async def test_ingest_with_previous_episode(store, G):
    a = await store.ingest(G, body(version_id='v1'))
    b = await store.ingest(G, body(version_id='v2', previous_episode_id=a.episode_id))
    assert b.episode_id and b.episode_id != a.episode_id


async def test_remove_partitions_edges(store, db, G):
    a = await store.ingest(G, body(version_id='a1', content=A_CONTENT))
    b = await store.ingest(G, body(version_id='b1', content=B_CONTENT))
    shared_edge = edge_with_fact(b.edges, PREFERS[3]).uuid
    only_a_edge = edge_with_fact(a.edges, RUNS_TESTS[3]).uuid
    assert shared_edge == edge_with_fact(a.edges, PREFERS[3]).uuid  # one edge, two sources

    out = await store.remove(G, a.episode_id)
    assert [(u.uuid, u.episodes) for u in out.updated_edges] == [(shared_edge, [b.episode_id])]
    assert out.deleted_edges == [only_a_edge]
    assert await episode_names(db, G) == ['b1']


async def test_remove_unknown_episode(store, G):
    await store.ingest(G, body())
    with pytest.raises(NodeNotFoundError):
        await store.remove(G, str(uuid.uuid4()))


async def test_remove_in_missing_group_creates_no_graph(store, db, G):
    with pytest.raises(NodeNotFoundError):
        await store.remove(G, str(uuid.uuid4()))
    assert G not in await db.list_graphs()


async def test_ingest_too_large(store, G, settings):
    with pytest.raises(TooLarge):
        await store.ingest(G, body(content='é' * (settings.max_episode_bytes // 2 + 1)))


async def test_ingest_after_drop_rebuilds_indices(store, db, G):
    await store.ingest(G, body(version_id='v1'))
    await store.drop_group(G)
    assert G not in await db.list_graphs()

    out = await store.ingest(G, body(version_id='v2'))
    assert out.edges
    indexes = await db.select_graph(G).query('CALL db.indexes()')
    assert indexes.result_set  # the second ingest built the dropped graph's indices again


async def test_list_and_drop_groups(store, db):
    group, other = new_group(), 'other_' + uuid.uuid4().hex
    for name in (group, other):
        await db.select_graph(name).query('CREATE (:Thing {name: "x"})')
    try:
        groups = await store.list_groups()
        assert group in groups
        assert other not in groups

        await store.drop_group(group)
        assert group not in await store.list_groups()
        assert group not in await db.list_graphs()
        assert other in await db.list_graphs()  # drop_group touches only its own graph
    finally:
        await db.select_graph(other).delete()


async def test_drop_missing_group_is_not_an_error(store):
    await store.drop_group(new_group())


async def test_health_without_embedder(store):
    h = await store.health()
    assert h == {'ok': False, 'falkordb': True, 'embedder': False, 'llm': True}


class EmbedRecorder:
    """A MockTransport handler that records each embedding request's read timeout and answers
    from `results`, True for a 200 with a vector and False for a 500, repeating the last."""

    def __init__(self, *results: bool):
        self.results = list(results) or [True]
        self.timeouts: list[float] = []

    def __call__(self, request: httpx.Request) -> httpx.Response:
        assert request.url.path == '/v1/embeddings'
        self.timeouts.append(request.extensions['timeout']['read'])
        ok = self.results.pop(0) if len(self.results) > 1 else self.results[0]
        return embeddings_ok(request) if ok else httpx.Response(500)


def recording_store(settings, recorder: EmbedRecorder) -> GraphStore:
    return GraphStore(settings, http=httpx.AsyncClient(transport=httpx.MockTransport(recorder)))


async def test_health_ok_once_the_embedder_is_warm(settings):
    recorder = EmbedRecorder()
    store = recording_store(settings, recorder)
    try:
        await store.warm_embedder()
        assert await store.health() == {'ok': True, 'falkordb': True, 'embedder': True, 'llm': True}
        assert recorder.timeouts == [graph.WARM_TIMEOUT_SECONDS, graph.EMBED_TIMEOUT_SECONDS]
    finally:
        await store.aclose()


async def test_cold_health_warms_instead_of_pinging(settings):
    """A short ping would cancel the model load it started, so a cold store never sends one:
    it reports the embedder down and loads the model in the background with the long timeout."""
    recorder = EmbedRecorder()
    store = recording_store(settings, recorder)
    try:
        assert (await store.health())['embedder'] is False
        await store._warm_task
        assert recorder.timeouts == [graph.WARM_TIMEOUT_SECONDS]
        assert (await store.health())['embedder'] is True
    finally:
        await store.aclose()


async def test_concurrent_cold_health_starts_one_warm_up(settings):
    """Probes arriving while the model loads see it cold and join the running warm-up."""
    loaded = asyncio.Event()
    recorder = EmbedRecorder()

    async def slow_load(request: httpx.Request) -> httpx.Response:
        await loaded.wait()
        return recorder(request)

    store = GraphStore(settings, http=httpx.AsyncClient(transport=httpx.MockTransport(slow_load)))
    try:
        results = await asyncio.gather(store.health(), store.health(), store.health())
        assert [r['embedder'] for r in results] == [False, False, False]
        loaded.set()
        await store._warm_task
        assert recorder.timeouts == [graph.WARM_TIMEOUT_SECONDS]
    finally:
        await store.aclose()


async def test_warm_up_retries_until_the_model_loads(settings, monkeypatch):
    monkeypatch.setattr(graph, 'WARM_RETRY_SECONDS', 0)
    recorder = EmbedRecorder(False, False, True)
    store = recording_store(settings, recorder)
    try:
        await store.warm_embedder()
        assert recorder.timeouts == [graph.WARM_TIMEOUT_SECONDS] * 3
        assert (await store.health())['embedder'] is True
    finally:
        await store.aclose()


async def test_failed_ping_after_warm_goes_back_to_warming(settings):
    """Ollama restarting or unloading the model must not leave health pinging short forever."""
    recorder = EmbedRecorder(True, False, True)
    store = recording_store(settings, recorder)
    try:
        await store.warm_embedder()
        assert (await store.health())['embedder'] is False
        await store._warm_task
        assert recorder.timeouts == [
            graph.WARM_TIMEOUT_SECONDS,
            graph.EMBED_TIMEOUT_SECONDS,
            graph.WARM_TIMEOUT_SECONDS,
        ]
        assert (await store.health())['embedder'] is True
    finally:
        await store.aclose()


async def test_aclose_cancels_a_pending_warm_up(settings):
    loaded = asyncio.Event()

    async def never_loads(request: httpx.Request) -> httpx.Response:
        await loaded.wait()
        return embeddings_ok(request)

    store = GraphStore(settings, http=httpx.AsyncClient(transport=httpx.MockTransport(never_loads)))
    store.start_warming()
    task = store._warm_task
    await asyncio.sleep(0)
    await store.aclose()
    assert task.cancelled()


async def test_health_reports_falkordb_down(settings):
    store = GraphStore(dataclasses.replace(settings, falkordb_port=1))
    try:
        h = await store.health()
        assert (h['ok'], h['falkordb']) == (False, False)
    finally:
        await store.aclose()
