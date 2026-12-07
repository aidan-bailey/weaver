"""Runs against the compose `falkordb` service (graphiti/docker-compose.test.yml)."""

import dataclasses
import uuid

import httpx
import pytest
from falkordb.asyncio import FalkorDB

from app.graph import GraphStore


def new_group() -> str:
    return 'repo_' + uuid.uuid4().hex


def embeddings_ok(request: httpx.Request) -> httpx.Response:
    assert request.url.path == '/v1/embeddings'
    return httpx.Response(200, json={'data': [{'embedding': [0.1]}]})


@pytest.fixture
async def store(settings):
    s = GraphStore(settings)
    yield s
    await s.aclose()


@pytest.fixture
async def db(settings):
    d = FalkorDB(host=settings.falkordb_host, port=settings.falkordb_port)
    yield d
    await d.aclose()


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


async def test_health_ok_with_embedder(settings):
    http = httpx.AsyncClient(transport=httpx.MockTransport(embeddings_ok))
    store = GraphStore(settings, http=http)
    try:
        assert await store.health() == {'ok': True, 'falkordb': True, 'embedder': True, 'llm': True}
    finally:
        await store.aclose()


async def test_health_reports_falkordb_down(settings):
    store = GraphStore(dataclasses.replace(settings, falkordb_port=1))
    try:
        h = await store.health()
        assert (h['ok'], h['falkordb']) == (False, False)
    finally:
        await store.aclose()
