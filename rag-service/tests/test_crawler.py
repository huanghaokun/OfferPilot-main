from __future__ import annotations

import pytest

from continuous_rag.crawler import BlockedURLError, validate_public_url


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "url",
    [
        "file:///etc/passwd",
        "http://127.0.0.1/admin",
        "http://localhost/admin",
        "http://169.254.169.254/latest/meta-data",
        "http://user:password@example.com/private",
    ],
)
async def test_private_or_credentialed_urls_are_blocked(url: str) -> None:
    with pytest.raises(BlockedURLError):
        await validate_public_url(url)

