from fastapi import APIRouter, HTTPException, Request

from vector_embedding_service.payload_dtos import Payload

router = APIRouter()


# A synchronous route keeps CPU inference off the ASGI event loop.
@router.post("/vectorEmbeddings/")
def generate_embeddings(payload: Payload, request: Request):
    try:
        return request.app.state.controller.generate_embeddings(payload.name)
    except (ValueError, RuntimeError) as exc:
        raise HTTPException(503, "Embedding unavailable") from exc
