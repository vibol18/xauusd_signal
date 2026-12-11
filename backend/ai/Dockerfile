FROM python:3.12-slim AS builder
ARG INSTALL_TORCH=false
WORKDIR /build
RUN apt-get update && apt-get install -y --no-install-recommends gcc g++ libgomp1 && rm -rf /var/lib/apt/lists/*
COPY requirements.txt requirements-torch.txt ./
RUN pip install --no-cache-dir --timeout 120 --retries 5 --prefix=/install -r requirements.txt
# PyTorch is a large optional wheel: enable it explicitly when the LSTM path is required.
RUN if [ "$INSTALL_TORCH" = "true" ]; then pip install --no-cache-dir --timeout 120 --retries 5 --prefix=/install -r requirements-torch.txt; fi

FROM python:3.12-slim
WORKDIR /app
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 && rm -rf /var/lib/apt/lists/*
COPY --from=builder /install /usr/local
COPY app ./app
COPY tests ./tests
COPY requirements.txt .
RUN mkdir -p /app/models && touch /app/models/.gitkeep
ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1
EXPOSE 8000
HEALTHCHECK --interval=15s --timeout=5s --retries=10 \
  CMD python -c "import urllib.request;urllib.request.urlopen('http://localhost:8000/health',timeout=3)"
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "1"]
