from math import isfinite
from threading import Lock

from vector_embedding_service.models import DIMENSIONS


class VectorController:
    def __init__(self, model):
        self.model = model
        self.lock = Lock()

    def generate_embeddings(self, text: str) -> dict:
        with self.lock:
            values = self.model.encode(text, show_progress_bar=False).tolist()
        if len(values) != DIMENSIONS or not all(map(isfinite, values)):
            raise ValueError("Unexpected embedding output")
        return {"vector_embedding": values}
