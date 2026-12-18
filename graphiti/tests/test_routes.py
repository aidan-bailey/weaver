import httpx
import pytest
from graphiti_core.errors import NodeNotFoundError
from httpx import ASGITransport

from app.graph import EdgeOut, EntityOut, IngestOut, RemoveOut, UpdatedEdge
from app.main import create_app

GROUP = 'repo_' + 'a' * 32
AUTH = {'Authorization': 'Bearer t'}

INGEST = {
    'version_id': 'v1',
    'path': 'feedback-commits.md',
    'content': '- User prefers small commits',
    'author': 'claude',
    'agent': None,
    'loom_session': None,
    'reference_time': '2026-12-07T10:00:00Z',
    'previous_episode_id': None,
}

EDGE = EdgeOut(
    uuid='e1',
    fact='User prefers small commits',
    name='PREFERS',
    source=EntityOut(uuid='n1', name='User'),
    target=EntityOut(uuid='n2', name='small commits'),
    valid_at=None,
    invalid_at=None,
    expired_at=None,
    episodes=['ep1'],
)


class FakeStore:
    def __init__(self):
        self.dropped: list[str] = []
        self.ingested: list[tuple] = []
        self.removed: list[tuple] = []
        self.fail: Exception | None = None
        self.warming_started = False
        self.closed = False

    def start_warming(self):
        self.warming_started = True

    async def ingest(self, group, body):
        if self.fail:
            raise self.fail
        self.ingested.append((group, body))
        return IngestOut(episode_id='ep1', edges=[EDGE])

    async def remove(self, group, episode_id):
        if self.fail:
            raise self.fail
        self.removed.append((group, episode_id))
        return RemoveOut(deleted_edges=['e2'], updated_edges=[UpdatedEdge(uuid='e1', episodes=['ep0'])])

    async def health(self):
        return {'ok': True, 'falkordb': True, 'embedder': True, 'llm': True}

    async def list_groups(self):
        return [GROUP]

    async def drop_group(self, group):
        self.dropped.append(group)

    async def aclose(self):
        self.closed = True


@pytest.fixture
def store():
    return FakeStore()


@pytest.fixture
async def client(settings, store):
    app = create_app(settings, store, None)
    async with httpx.AsyncClient(transport=ASGITransport(app), base_url='http://test') as c:
        yield c


async def test_startup_warms_the_embedder_and_shutdown_closes_the_store(settings, store):
    app = create_app(settings, store, None)
    async with app.router.lifespan_context(app):
        assert store.warming_started
        assert not store.closed
    assert store.closed


async def test_health_needs_no_token(client):
    r = await client.get('/health')
    assert r.status_code == 200
    assert r.json() == {'ok': True, 'falkordb': True, 'embedder': True, 'llm': True}


@pytest.mark.parametrize('headers', [{}, {'Authorization': 'Bearer wrong'}, {'Authorization': 't'}, {'Authorization': 'Basic t'}])
async def test_routes_need_token(client, headers):
    routes = [
        ('GET', '/groups', None),
        ('DELETE', f'/groups/{GROUP}', None),
        ('POST', f'/groups/{GROUP}/episodes', INGEST),
        ('DELETE', f'/groups/{GROUP}/episodes/ep1', None),
    ]
    for method, path, body in routes:
        r = await client.request(method, path, headers=headers, json=body)
        assert (r.status_code, r.json()) == (401, {'error': 'unauthorized'})


async def test_list_groups_with_token(client):
    r = await client.get('/groups', headers=AUTH)
    assert (r.status_code, r.json()) == (200, {'groups': [GROUP]})


async def test_drop_group(client, store):
    r = await client.delete(f'/groups/{GROUP}', headers=AUTH)
    assert (r.status_code, r.content) == (204, b'')
    assert store.dropped == [GROUP]


@pytest.mark.parametrize('name', ['evil', 'repo_' + 'A' * 32, 'repo_' + 'a' * 31, 'repo_' + 'a' * 33])
async def test_drop_group_rejects_bad_name(client, store, name):
    r = await client.delete(f'/groups/{name}', headers=AUTH)
    assert (r.status_code, r.json()) == (400, {'error': 'invalid_group'})
    assert store.dropped == []


async def test_unknown_route_is_json(client):
    r = await client.get('/nope', headers=AUTH)
    assert (r.status_code, r.json()) == (404, {'error': 'not_found'})


async def test_ingest(client, store):
    r = await client.post(f'/groups/{GROUP}/episodes', headers=AUTH, json=INGEST)
    assert r.status_code == 200
    assert r.json() == {
        'episode_id': 'ep1',
        'edges': [
            {
                'uuid': 'e1',
                'fact': 'User prefers small commits',
                'name': 'PREFERS',
                'source': {'uuid': 'n1', 'name': 'User'},
                'target': {'uuid': 'n2', 'name': 'small commits'},
                'valid_at': None,
                'invalid_at': None,
                'expired_at': None,
                'episodes': ['ep1'],
            }
        ],
    }
    [(group, body)] = store.ingested
    assert (group, body.version_id, body.reference_time.isoformat()) == (GROUP, 'v1', '2026-12-07T10:00:00+00:00')


async def test_ingest_too_large(client, store, settings):
    big = {**INGEST, 'content': 'x' * (settings.max_episode_bytes + 1)}
    r = await client.post(f'/groups/{GROUP}/episodes', headers=AUTH, json=big)
    assert (r.status_code, r.json()) == (413, {'error': 'episode_too_large'})
    assert store.ingested == []


async def test_ingest_at_size_cap(client, store, settings):
    exact = {**INGEST, 'content': 'x' * settings.max_episode_bytes}
    r = await client.post(f'/groups/{GROUP}/episodes', headers=AUTH, json=exact)
    assert r.status_code == 200


@pytest.mark.parametrize(
    'body',
    [
        {k: v for k, v in INGEST.items() if k != 'version_id'},
        {**INGEST, 'reference_time': 'yesterday'},
        {**INGEST, 'content': None},
    ],
)
async def test_ingest_invalid_request(client, store, body):
    r = await client.post(f'/groups/{GROUP}/episodes', headers=AUTH, json=body)
    assert (r.status_code, r.json()) == (400, {'error': 'invalid_request'})
    assert store.ingested == []


async def test_ingest_upstream_failure(client, store):
    store.fail = RuntimeError('LLM down')
    r = await client.post(f'/groups/{GROUP}/episodes', headers=AUTH, json=INGEST)
    assert (r.status_code, r.json()) == (502, {'error': 'upstream_failed'})


async def test_episode_routes_reject_bad_group(client, store):
    r = await client.post('/groups/evil/episodes', headers=AUTH, json=INGEST)
    assert (r.status_code, r.json()) == (400, {'error': 'invalid_group'})
    r = await client.delete('/groups/evil/episodes/ep1', headers=AUTH)
    assert (r.status_code, r.json()) == (400, {'error': 'invalid_group'})
    assert (store.ingested, store.removed) == ([], [])


async def test_remove(client, store):
    r = await client.delete(f'/groups/{GROUP}/episodes/ep1', headers=AUTH)
    assert (r.status_code, r.json()) == (200, {'deleted_edges': ['e2'], 'updated_edges': [{'uuid': 'e1', 'episodes': ['ep0']}]})
    assert store.removed == [(GROUP, 'ep1')]


async def test_remove_unknown(client, store):
    store.fail = NodeNotFoundError('ep1')
    r = await client.delete(f'/groups/{GROUP}/episodes/ep1', headers=AUTH)
    assert (r.status_code, r.json()) == (404, {'error': 'episode_not_found'})


async def test_remove_upstream_failure(client, store):
    store.fail = ConnectionError('FalkorDB down')
    r = await client.delete(f'/groups/{GROUP}/episodes/ep1', headers=AUTH)
    assert (r.status_code, r.json()) == (502, {'error': 'upstream_failed'})
