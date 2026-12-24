FROM python:3.12-slim

WORKDIR /app
COPY pyproject.toml README.md ./
COPY src ./src
RUN pip install --no-cache-dir ".[local-embeddings,browser]" \
    && python -m playwright install --with-deps chromium

ENV RAG_DATABASE_PATH=/data/continuous-rag.db
ENV RAG_BROWSER_CHANNEL=
VOLUME ["/data"]
EXPOSE 8080
CMD ["uvicorn", "continuous_rag.api:app", "--host", "0.0.0.0", "--port", "8080"]

