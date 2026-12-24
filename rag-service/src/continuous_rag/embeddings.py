from __future__ import annotations

import hashlib
import math
import os
import re
import threading
from typing import Any, Protocol, Sequence

import httpx


class Embedder(Protocol):
    model: str

    async def embed_documents(self, texts: Sequence[str]) -> list[list[float]]: ...

    async def embed_query(self, text: str) -> list[float]: ...


_ASCII_WORD = re.compile(r"[a-zA-Z0-9_+#.-]+")
_CJK_RUN = re.compile(r"[\u3400-\u9fff]+")


def tokenize(text: str) -> list[str]:
    lowered = text.lower()
    tokens = _ASCII_WORD.findall(lowered)
    for run in _CJK_RUN.findall(lowered):
        tokens.extend(run)
        tokens.extend(run[index : index + 2] for index in range(len(run) - 1))
    return [token for token in tokens if token.strip()]


class HashingEmbedder:
    """Dependency-free lexical vector baseline, not a semantic embedding model."""

    def __init__(self, dimensions: int = 384) -> None:
        self.dimensions = dimensions
        self.model = f"hashing-lexical-{dimensions}"

    async def embed_documents(self, texts: Sequence[str]) -> list[list[float]]:
        return [self._one(text) for text in texts]

    async def embed_query(self, text: str) -> list[float]:
        return self._one(text)

    def _one(self, text: str) -> list[float]:
        vector = [0.0] * self.dimensions
        for token in tokenize(text):
            digest = hashlib.blake2b(token.encode("utf-8"), digest_size=8).digest()
            index = int.from_bytes(digest[:4], "big") % self.dimensions
            sign = 1.0 if digest[4] & 1 else -1.0
            vector[index] += sign
        norm = math.sqrt(sum(value * value for value in vector))
        return [value / norm for value in vector] if norm else vector


class OpenAICompatibleEmbedder:
    def __init__(self, *, base_url: str, api_key: str, model: str, timeout_seconds: float = 30.0) -> None:
        if not api_key:
            raise ValueError("embedding API key is required")
        self.base_url = base_url.rstrip("/")
        self.api_key = api_key
        self.model = model
        self.timeout_seconds = timeout_seconds

    async def embed_documents(self, texts: Sequence[str]) -> list[list[float]]:
        if not texts:
            return []
        async with httpx.AsyncClient(timeout=self.timeout_seconds) as client:
            response = await client.post(
                f"{self.base_url}/embeddings",
                headers={"Authorization": f"Bearer {self.api_key}"},
                json={"model": self.model, "input": list(texts)},
            )
        response.raise_for_status()
        payload = response.json()
        data = sorted(payload.get("data", []), key=lambda item: item.get("index", 0))
        vectors = [item["embedding"] for item in data]
        if len(vectors) != len(texts):
            raise RuntimeError("embedding provider returned an unexpected vector count")
        return vectors

    async def embed_query(self, text: str) -> list[float]:
        return (await self.embed_documents([text]))[0]


class LocalTransformersEmbedder:
    """Local BERT-style embedding with CLS pooling and L2 normalization."""

    def __init__(
        self,
        *,
        model_name: str,
        device: str = "auto",
        batch_size: int = 32,
        query_prefix: str = "",
        max_length: int = 512,
    ) -> None:
        if batch_size < 1:
            raise ValueError("embedding batch size must be positive")
        self.model_name = model_name
        self.device_name = device
        self.batch_size = batch_size
        self.query_prefix = query_prefix
        self.max_length = max_length
        self.model = f"transformers:{model_name}:cls-l2:v1"
        self._tokenizer: Any | None = None
        self._network: Any | None = None
        self._device: Any | None = None
        self._lock = threading.Lock()

    async def embed_documents(self, texts: Sequence[str]) -> list[list[float]]:
        import asyncio

        return await asyncio.to_thread(self._encode, list(texts))

    async def embed_query(self, text: str) -> list[float]:
        values = await self.embed_documents([f"{self.query_prefix}{text}"])
        return values[0]

    def _load(self) -> None:
        if self._network is not None:
            return
        try:
            os.environ.setdefault("USE_TF", "0")
            os.environ.setdefault("USE_FLAX", "0")
            import torch
            from transformers.utils import import_utils

            # This service is text-only. Avoid importing an unrelated torchvision build;
            # mixed CUDA environments commonly have torch/torchvision ABI mismatches.
            import_utils._torchvision_available = False
            from transformers import AutoModel, AutoTokenizer
        except ImportError as exc:
            raise RuntimeError(
                "local embeddings require: pip install -e '.[local-embeddings]'"
            ) from exc
        device_name = self.device_name
        if device_name == "auto":
            device_name = "cuda" if torch.cuda.is_available() else "cpu"
        self._device = torch.device(device_name)
        self._tokenizer = AutoTokenizer.from_pretrained(self.model_name)
        self._network = AutoModel.from_pretrained(self.model_name).to(self._device)
        self._network.eval()

    def _encode(self, texts: list[str]) -> list[list[float]]:
        if not texts:
            return []
        with self._lock:
            self._load()
            import torch

            output: list[list[float]] = []
            for offset in range(0, len(texts), self.batch_size):
                batch = texts[offset : offset + self.batch_size]
                encoded = self._tokenizer(
                    batch,
                    padding=True,
                    truncation=True,
                    max_length=self.max_length,
                    return_tensors="pt",
                )
                encoded = {key: value.to(self._device) for key, value in encoded.items()}
                with torch.inference_mode():
                    model_output = self._network(**encoded)
                    embeddings = model_output.last_hidden_state[:, 0]
                    embeddings = torch.nn.functional.normalize(embeddings, p=2, dim=1)
                output.extend(embeddings.float().cpu().tolist())
            return output


def cosine_similarity(left: Sequence[float], right: Sequence[float]) -> float:
    if len(left) != len(right) or not left:
        return 0.0
    dot = sum(a * b for a, b in zip(left, right, strict=True))
    left_norm = math.sqrt(sum(value * value for value in left))
    right_norm = math.sqrt(sum(value * value for value in right))
    if left_norm == 0 or right_norm == 0:
        return 0.0
    return dot / (left_norm * right_norm)

