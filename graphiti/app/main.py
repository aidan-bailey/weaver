"""The HTTP surface of the Graphiti service."""

import hmac
import os
from contextlib import asynccontextmanager
from typing import Any

from fastapi import Depends, FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse, Response
from graphiti_core.llm_client import LLMClient
from starlette.exceptions import HTTPException

from app.graph import GROUP_RE, GraphStore
from app.settings import Settings, load_settings


class ApiError(Exception):
    def __init__(self, status: int, key: str):
        self.status = status
        self.key = key


def create_app(settings: Settings, store: GraphStore, llm: LLMClient | None) -> FastAPI:
    @asynccontextmanager
    async def lifespan(_: FastAPI):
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

    @app.delete('/groups/{group}', status_code=204, dependencies=[Depends(require_token)])
    async def drop_group(group: str) -> Response:
        if not GROUP_RE.match(group):
            raise ApiError(400, 'invalid_group')
        await store.drop_group(group)
        return Response(status_code=204)

    return app


def build_app() -> FastAPI:
    """The uvicorn app factory: settings from the environment, the real store, no LLM client yet."""
    settings = load_settings(os.environ)
    return create_app(settings, GraphStore(settings), None)
