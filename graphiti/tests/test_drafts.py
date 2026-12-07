import httpx
import pytest
from httpx import ASGITransport

from app.main import create_app
from tests.fakes import FakeLLM

AUTH = {'Authorization': 'Bearer t'}

BODY = {
    'files': [{'path': 'a.md', 'content': '---\nname: a\n---\nUser prefers tabs'}],
    'issues': [
        {
            'kind': 'invalid',
            'facts': [{'fact': 'User prefers tabs', 'replaced_by': ['User prefers spaces']}],
        }
    ],
}


class FailingLLM(FakeLLM):
    async def _generate_response(self, *args, **kwargs):
        raise RuntimeError('model down')


async def post_draft(settings, llm, body=BODY):
    app = create_app(settings, None, llm)
    async with httpx.AsyncClient(transport=ASGITransport(app), base_url='http://test') as c:
        return await c.post('/proposals/draft', json=body, headers=AUTH)


async def test_draft_passes_files_and_issues(settings):
    prompts: list[str] = []
    reply = {'files': [{'path': 'a.md', 'content': 'x'}], 'reason': 'r'}

    def capture(prompt: str) -> dict:
        prompts.append(prompt)
        return reply

    r = await post_draft(settings, FakeLLM({'DraftOut': capture}))

    assert r.status_code == 200
    assert r.json() == reply
    assert len(prompts) == 1
    for text in ('a.md', 'User prefers tabs', 'User prefers spaces', 'invalid'):
        assert text in prompts[0]


async def test_draft_empty_files_allowed(settings):
    r = await post_draft(settings, FakeLLM({'DraftOut': {'files': [], 'reason': 'nothing to change'}}))

    assert r.status_code == 200
    assert r.json() == {'files': [], 'reason': 'nothing to change'}


async def test_draft_llm_failure(settings):
    r = await post_draft(settings, FailingLLM())

    assert r.status_code == 502
    assert r.json() == {'error': 'upstream_failed'}


async def test_draft_without_llm(settings):
    r = await post_draft(settings, None)

    assert r.status_code == 502
    assert r.json() == {'error': 'upstream_failed'}


@pytest.mark.parametrize(
    'body',
    [
        {},
        {'files': [{'path': 'a.md'}], 'issues': []},
        {'files': [], 'issues': [{'kind': 'stale', 'facts': []}]},
    ],
)
async def test_draft_rejects_a_malformed_body(settings, body):
    r = await post_draft(settings, FakeLLM(), body)

    assert r.status_code == 400
    assert r.json() == {'error': 'invalid_request'}


async def test_draft_needs_a_token(settings):
    app = create_app(settings, None, FakeLLM())
    async with httpx.AsyncClient(transport=ASGITransport(app), base_url='http://test') as c:
        r = await c.post('/proposals/draft', json=BODY)

    assert r.status_code == 401
