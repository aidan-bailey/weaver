import httpx
import pytest
from httpx import ASGITransport

from app.main import create_app

GROUP = 'repo_' + 'a' * 32
AUTH = {'Authorization': 'Bearer t'}


class FakeStore:
    def __init__(self):
        self.dropped: list[str] = []

    async def health(self):
        return {'ok': True, 'falkordb': True, 'embedder': True, 'llm': True}

    async def list_groups(self):
        return [GROUP]

    async def drop_group(self, group):
        self.dropped.append(group)

    async def aclose(self):
        pass


@pytest.fixture
def store():
    return FakeStore()


@pytest.fixture
async def client(settings, store):
    app = create_app(settings, store, None)
    async with httpx.AsyncClient(transport=ASGITransport(app), base_url='http://test') as c:
        yield c


async def test_health_needs_no_token(client):
    r = await client.get('/health')
    assert r.status_code == 200
    assert r.json() == {'ok': True, 'falkordb': True, 'embedder': True, 'llm': True}


@pytest.mark.parametrize('headers', [{}, {'Authorization': 'Bearer wrong'}, {'Authorization': 't'}, {'Authorization': 'Basic t'}])
async def test_routes_need_token(client, headers):
    for method, path in [('GET', '/groups'), ('DELETE', f'/groups/{GROUP}')]:
        r = await client.request(method, path, headers=headers)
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
