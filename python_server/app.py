from contextlib import asynccontextmanager

from fastapi import FastAPI

from router.router import router
from vector_embedding_service.models import load_model
from vector_embedding_service.vector_embedding import VectorController


@asynccontextmanager
async def lifespan(app: FastAPI):
    # Download or load once per worker. A failed load fails startup and the
    # health endpoint never announces that an unloaded model is ready.
    app.state.controller = VectorController(load_model())
    yield


app = FastAPI(title="Semantic embeddings", lifespan=lifespan)
app.include_router(router, prefix="/v1")


@app.get("/healthz")
def health():
    return {"status": "ok"}
