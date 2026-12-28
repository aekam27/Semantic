from unittest import TestCase
from unittest.mock import patch

from fastapi.testclient import TestClient

from app import app

ENDPOINT = "/v1/vectorEmbeddings/"


class TestSidecar(TestCase):
    def setUp(self):
        self.loader = self.enterContext(patch("app.load_model"))
        self.model = self.loader.return_value
        self.model.encode.return_value.tolist.return_value = [0.25] * 384
        self.client = self.enterContext(TestClient(app))

    def test_ready(self):
        self.assertEqual(self.client.get("/healthz").json(), {"status": "ok"})

    def test_load_once_and_encode_trimmed_text(self):
        for text in ("first", "second"):
            r = self.client.post(ENDPOINT, json={"name": f" {text} "})
            self.assertEqual(r.status_code, 200)
            self.assertEqual(r.json(), {"vector_embedding": [0.25] * 384})
            self.model.encode.assert_called_with(text, show_progress_bar=False)
        self.loader.assert_called_once_with()

    def test_reject_bad_input_before_inference(self):
        for data in ({}, {"name": " "}, {"name": 1}, {"name": None},
                     {"name": "x", "other": True}, {"name": "a" * 8193}):
            with self.subTest(data=str(data)[:30]):
                self.assertEqual(self.client.post(ENDPOINT, json=data).status_code, 422)
        self.model.encode.assert_not_called()

    def test_invalid_output(self):
        for values in ([], [0.5], [float("nan")] * 384, [float("inf")] * 384):
            self.model.encode.return_value.tolist.return_value = values
            self.assertEqual(self.client.post(ENDPOINT, json={"name": "test"}).status_code, 503)

    def test_model_error_is_redacted(self):
        self.model.encode.side_effect = RuntimeError("private failure details")
        r = self.client.post(ENDPOINT, json={"name": "test"})
        self.assertEqual(r.status_code, 503)
        self.assertNotIn("private", r.text)

    def test_startup_fails_if_loading_fails(self):
        with patch("app.load_model", side_effect=RuntimeError("unavailable")):
            with self.assertRaises(RuntimeError), TestClient(app):
                pass
