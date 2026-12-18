"""The HTTP surface of the Graphiti service."""

import hmac
import logging
import os
from contextlib import asynccontextmanager
from typing import Any

from fastapi import Depends, FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse, Response
from graphiti_core.errors import NodeNotFoundError
from graphiti_core.llm_client import LLMClient
from starlette.exceptions import HTTPException

from app.clients import build_cross_encoder, build_embedder, build_llm
from app.drafts import DraftBody, DraftOut, draft_proposal
from app.graph import GROUP_RE, GraphStore, IngestBody, IngestOut, RemoveOut, TooLarge, check_episode_size
from app.settings import Settings, load_settings

log = logging.getLogger(__name__)


class ApiError(Exception):
    def __init__(self, status: int, key: str):
        self.status = status
        self.key = key


def create_app(settings: Settings, store: GraphStore, llm: LLMClient | None) -> FastAPI:
    @asynccontextmanager
    async def lifespan(_: FastAPI):
        # Load the embedding model now rather than on the first health probe.
        store.start_warming()
        yield
        await store.aclose()

    app = FastAPI(title='weaver-graphiti', lifespan=lifespan)
    app.state.settings = settings
    app.state.store = store
    app.state.llm = llm

    @app.exception_handler(ApiError)
    async def api_error(_: Request, e: ApiError) -> JSONResponse:
        return JSONResponse({'error': e.key}, status_code=e.status)

    @app.exception_handler(RequestValidationError)
    async def invalid_request(_: Request, __: RequestValidationError) -> JSONResponse:
        return JSONResponse({'error': 'invalid_request'}, status_code=400)

    @app.exception_handler(HTTPException)
    async def http_error(_: Request, e: HTTPException) -> JSONResponse:
        key = 'not_found' if e.status_code == 404 else 'invalid_request'
        return JSONResponse({'error': key}, status_code=e.status_code)

    def require_token(request: Request) -> None:
        header = request.headers.get('authorization', '')
        scheme, _, presented = header.partition(' ')
        if scheme.lower() != 'bearer' or not hmac.compare_digest(presented.encode(), settings.token.encode()):
            raise ApiError(401, 'unauthorized')

    @app.get('/health')
    async def health() -> dict[str, bool]:
        return await store.health()

    @app.get('/groups', dependencies=[Depends(require_token)])
    async def list_groups() -> dict[str, Any]:
        return {'groups': await store.list_groups()}

    def valid_group(group: str) -> str:
        if not GROUP_RE.match(group):
            raise ApiError(400, 'invalid_group')
        return group

    @app.delete('/groups/{group}', status_code=204, dependencies=[Depends(require_token)])
    async def drop_group(group: str = Depends(valid_group)) -> Response:
        await store.drop_group(group)
        return Response(status_code=204)

    @app.post('/groups/{group}/episodes', dependencies=[Depends(require_token)])
    async def ingest(body: IngestBody, group: str = Depends(valid_group)) -> IngestOut:
        try:
            # Checked here too, so an oversized episode never waits on the group's lock.
            check_episode_size(settings, body)
            return await store.ingest(group, body)
        except TooLarge:
            raise ApiError(413, 'episode_too_large') from None
        except Exception:
            log.exception('ingest of version %s into %s failed', body.version_id, group)
            raise ApiError(502, 'upstream_failed') from None

    @app.delete('/groups/{group}/episodes/{episode_id}', dependencies=[Depends(require_token)])
    async def remove(episode_id: str, group: str = Depends(valid_group)) -> RemoveOut:
        try:
            return await store.remove(group, episode_id)
        except NodeNotFoundError:
            raise ApiError(404, 'episode_not_found') from None
        except Exception:
            log.exception('removal of episode %s from %s failed', episode_id, group)
            raise ApiError(502, 'upstream_failed') from None

    @app.post('/proposals/draft', dependencies=[Depends(require_token)])
    async def draft(body: DraftBody) -> DraftOut:
        try:
            if app.state.llm is None:
                raise RuntimeError('no LLM is configured')
            return await draft_proposal(app.state.llm, body)
        except Exception:
            log.exception('drafting a proposal for %d files failed', len(body.files))
            raise ApiError(502, 'upstream_failed') from None

    return app


def build_app() -> FastAPI:
    """The uvicorn app factory: settings from the environment and the real clients."""
    settings = load_settings(os.environ)
    llm = build_llm(settings)
    store = GraphStore(
        settings, llm=llm, embedder=build_embedder(settings), cross_encoder=build_cross_encoder(settings)
    )
    return create_app(settings, store, llm)
