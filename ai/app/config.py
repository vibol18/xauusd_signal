"""Environment-driven configuration (pydantic-settings v2)."""
from __future__ import annotations

from functools import lru_cache

from pydantic import AliasChoices, ConfigDict, Field
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    """All runtime knobs. Env vars are uppercase (see ARCHITECTURE.md)."""

    model_config = SettingsConfigDict(
        env_file=".env", env_file_encoding="utf-8", extra="ignore", case_sensitive=False
    )

    database_url: str = Field(
        default="postgresql://xau:xau@localhost:5432/xau_signals",
        validation_alias=AliasChoices("DATABASE_URL", "database_url"),
    )
    redis_url: str = Field(
        default="redis://localhost:6379/0",
        validation_alias=AliasChoices("REDIS_URL", "redis_url"),
    )
    signal_min_confluence: float = Field(
        default=70.0, validation_alias=AliasChoices("SIGNAL_MIN_CONFLUENCE", "signal_min_confluence")
    )
    signal_min_ml_confidence: float = Field(
        default=65.0,
        validation_alias=AliasChoices("SIGNAL_MIN_ML_CONFIDENCE", "signal_min_ml_confidence"),
    )
    news_block_minutes: int = Field(
        default=30, validation_alias=AliasChoices("NEWS_BLOCK_MINUTES", "news_block_minutes")
    )
    llm_api_key: str = Field(
        default="", validation_alias=AliasChoices("LLM_API_KEY", "llm_api_key")
    )
    llm_api_url: str = Field(
        default="https://api.openai.com/v1/chat/completions",
        validation_alias=AliasChoices("LLM_API_URL", "llm_api_url"),
    )
    llm_model: str = Field(
        default="gpt-4o-mini", validation_alias=AliasChoices("LLM_MODEL", "llm_model")
    )
    enable_llm_news_sentiment: bool = Field(
        default=False,
        validation_alias=AliasChoices("ENABLE_LLM_NEWS_SENTIMENT", "enable_llm_news_sentiment"),
    )
    ai_auto_retrain: bool = Field(
        default=False, validation_alias=AliasChoices("AI_AUTO_RETRAIN", "ai_auto_retrain")
    )
    retrain_cron: str = Field(
        default="0 3 * * 0", validation_alias=AliasChoices("RETRAIN_CRON", "retrain_cron")
    )
    log_level: str = Field(
        default="INFO", validation_alias=AliasChoices("LOG_LEVEL", "log_level")
    )
    concept_weights_json: str = Field(
        default="{}", validation_alias=AliasChoices("CONCEPT_WEIGHTS_JSON", "concept_weights_json")
    )
    model_dir: str = Field(
        default="models", validation_alias=AliasChoices("MODEL_DIR", "model_dir")
    )
    backtest_max_bars: int = Field(
        default=600, validation_alias=AliasChoices("BACKTEST_MAX_BARS", "backtest_max_bars")
    )
    llm_timeout_seconds: float = Field(
        default=2.0, validation_alias=AliasChoices("LLM_TIMEOUT_SECONDS", "llm_timeout_seconds")
    )

    @property
    def model_directory(self):  # type: ignore[no-untyped-def]
        from pathlib import Path

        return Path(self.model_dir)


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    """Singleton settings instance; env is read once per process."""
    return Settings()


__all__ = ["Settings", "get_settings"]
