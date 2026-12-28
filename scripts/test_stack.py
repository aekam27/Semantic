"""Exercise two API instances with a real encoder, Redis and local search servers."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager
import gzip
import json
import math
import os
from pathlib import Path
import secrets
import signal
import socket
import subprocess
import sys
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

from pymongo import MongoClient
from pymongo.errors import PyMongoError
from pymongo.operations import SearchIndexModel


ROOT = Path(__file__).resolve().parents[1]
HOST = "127.0.0.1"
DOCS = [
    ("Garden", "Plant vegetable seeds in fertile soil and water them each morning."),
    ("Travel", "Book a flight and reserve your airline tickets online."),
    ("Account", "Reset a forgotten password using the recovery link in your email."),
]
QUESTIONS = [
    ("I forgot my password. How do I sign in again?", "Account"),
    ("How can I grow vegetables in my garden?", "Garden"),
    ("Where can I buy a plane ticket?", "Travel"),
]


def request(url, payload=None, *, headers=None, status=200, method=None, compressed=False):
    data = json.dumps(payload).encode() if payload is not None else None
    req = Request(url, data, {"Content-Type": "application/json", **(headers or {})}, method=method)
    try:
        response = urlopen(req, timeout=25)
    except HTTPError as exc:
        response = exc
    with response:
        if response.status != status:
            raise AssertionError(f"{req.get_method()} {url} got {response.status}, expected {status}")
        if status >= 300:
            return response.headers
        body = response.read()
        if compressed:
            assert response.headers.get("Content-Encoding") == "gzip"
            body = gzip.decompress(body)
        return json.loads(body) if body else None


def wait_for(label, ready, process=None):
    deadline = time.monotonic() + 150
    while time.monotonic() < deadline:
        if process and process.poll() is not None:
            raise RuntimeError(f"{label} exited before startup")
        try:
            if ready():
                print(f"Ready: {label}", flush=True)
                return
        except (OSError, URLError, PyMongoError, AssertionError):
            pass
        time.sleep(2)
    raise TimeoutError(f"Timed out waiting for {label}")


def port():
    with socket.socket() as sock:
        sock.bind((HOST, 0))
        return sock.getsockname()[1]


@contextmanager
def serve(args, address, env, cwd=ROOT):
    child = subprocess.Popen(args, cwd=cwd, env=env)
    try:
        wait_for(address, lambda: request(address + "/healthz")["status"] == "ok", child)
        yield address
    finally:
        if child.poll() is None:
            # Let Uvicorn return through Python's normal cleanup path. On macOS
            # re-raising SIGTERM skips the model's semaphore finalizers.
            child.send_signal(signal.SIGINT)
            try:
                child.wait(timeout=20)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()
                raise
            if child.returncode != 0:
                raise RuntimeError(f"Unexpected shutdown status {child.returncode}")


def seed_elastic(stack, endpoint, name, docs):
    wait_for("Elasticsearch", lambda: request(endpoint)["version"])
    url = f"{endpoint}/{name}"
    mapping = {"type": "dense_vector", "dims": 384, "index": True, "similarity": "cosine"}
    request(url, {"mappings": {"properties": {"embedding": mapping}}}, method="PUT")
    stack.callback(request, url, method="DELETE")
    for i, doc in enumerate(docs):
        request(f"{url}/_doc/{i}", doc, method="PUT", status=201)
    request(url + "/_refresh", method="POST")


def seed_atlas(stack, uri, name, docs):
    client = stack.enter_context(MongoClient(uri, serverSelectionTimeoutMS=3000))
    wait_for("MongoDB", lambda: client.admin.command("ping")["ok"])
    collection = client[name]["vectormap"]
    client[name].create_collection("vectormap")
    stack.callback(collection.drop)
    collection.insert_many(docs)
    field = {"type": "vector", "path": "embedding", "numDimensions": 384, "similarity": "cosine"}
    model = SearchIndexModel(name=name, type="vectorSearch", definition={"fields": [field]})
    collection.create_search_index(model=model)

    def searchable():
        if not any(index.get("queryable") for index in collection.list_search_indexes(name)):
            return False
        stage = {"index": name, "path": "embedding", "queryVector": docs[0]["embedding"],
                 "numCandidates": 100, "limit": len(docs)}
        return len(list(collection.aggregate([{"$vectorSearch": stage}]))) == len(docs)

    wait_for("Atlas Local vector index", searchable)


def check(apis, key, name, routes):
    a, b = apis
    creds = {"email": "tester@example.test"}
    request(a + "/generateToken", creds, status=401)
    request(b + "/generateToken", creds, headers={"X-API-Key": "wrong"}, status=401)

    def issue(i):
        return request(apis[i % 2] + "/generateToken", creds, headers={"X-API-Key": key})["token"]

    with ThreadPoolExecutor(8) as pool:
        tokens = list(pool.map(issue, range(24)))
    assert len(set(tokens)) == len(tokens)

    def auth(i):
        return {"Authorization": f"Bearer {tokens[i]}"}

    def revoke(i):
        request(apis[1 - i % 2] + "/revokeToken", {}, headers=auth(i), status=204)

    with ThreadPoolExecutor(8) as pool:
        list(pool.map(revoke, range(1, len(tokens))))
    print("PASS 24 concurrent sessions issued and usable across instances", flush=True)
    for route in routes:
        url = b + "/" + route
        base = dict(path="embedding", searchIndex=name, project="title", limit=1)
        request(url, base, status=401)
        request(url, base, headers=auth(0), status=400)
        for text, expected in QUESTIONS:
            result = request(url, dict(base, text=text), headers={**auth(0), "Accept-Encoding": "gzip"},
                             compressed=True)["data"]
            assert len(result) == 1 and set(result[0]) == {"title", "_id"}
            assert result[0]["title"] == expected, f"{route} expected {expected}"
        result = request(url, dict(base, text=QUESTIONS[0][0], limit=200), headers=auth(0))["data"]
        assert len(result) == 3 and result[0]["title"] == "Account"
        print(f"PASS {route} three top matches, projections, limits and gzip", flush=True)

    revoke(0)
    request(a + "/" + routes[0], {}, headers=auth(0), status=403)
    # Two rejected and 24 successful issuances consume the shared budget.
    headers = request(b + "/generateToken", creds, status=429)
    assert 1 <= int(headers["Retry-After"]) <= 60
    print("PASS revocation and shared rate limit", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--redis-port", type=int, default=16379)
    parser.add_argument("--mongo-port", type=int, default=27018)
    parser.add_argument("--elastic-port", type=int, default=19200)
    parser.add_argument("--elastic-only", action="store_true")
    parser.add_argument("--embedding-port", type=int, help="Reuse a running local sidecar")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Run without Python optimization so all assertions execute")
    name = "semantic_test_" + secrets.token_hex(8)
    with ExitStack() as stack:
        p = args.embedding_port or port()
        sidecar = f"http://{HOST}:{p}"
        if not args.embedding_port:
            stack.enter_context(serve(
                [sys.executable, "-m", "uvicorn", "app:app", "--host", HOST, "--port", str(p)],
                sidecar, os.environ.copy(), ROOT / "python_server"))
        endpoint = sidecar + "/v1/vectorEmbeddings/"
        docs = []
        for title, text in DOCS:
            vector = request(endpoint, {"name": text})["vector_embedding"]
            assert len(vector) == 384 and all(map(math.isfinite, vector))
            docs.append(dict(title=title, embedding=vector))
        elastic = f"http://{HOST}:{args.elastic_port}"
        seed_elastic(stack, elastic, name, docs)
        mongo = ""
        routes = ["eget"]
        if not args.elastic_only:
            mongo = f"mongodb://{HOST}:{args.mongo_port}/?directConnection=true"
            seed_atlas(stack, mongo, name, docs)
            routes.append("mget")
        key = secrets.token_urlsafe(40)
        env = dict(JWT_SECRET=secrets.token_urlsafe(40), TOKEN_ISSUER_KEY=key,
                   ELASTICSEARCH_URL=elastic, ELASTICSEARCH_INDEX=name,
                   MONGODB_URI=mongo, MONGODB_DATABASE=name,
                   EMBEDDING_SERVICE_URL=endpoint, TOKEN_RPM="26",
                   REDIS_ADDR=f"{HOST}:{args.redis_port}")
        apis = []
        for _ in range(2):
            addr = f"{HOST}:{port()}"
            url = stack.enter_context(serve([str(args.binary.resolve())], "http://" + addr,
                                            dict(env, ADDR=addr)))
            apis.append(url + "/v1")
        check(apis, key, name, routes)
    print("PASS temporary indexes cleaned up and processes stopped")


if __name__ == "__main__":
    main()
