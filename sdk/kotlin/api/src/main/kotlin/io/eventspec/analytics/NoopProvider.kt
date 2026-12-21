package io.eventspec.analytics

/**
 * A provider that accepts every call and discards it.
 *
 * Use it as a safe default when analytics is disabled, in local development, or in tests that only
 * exercise hooks.
 */
class NoopProvider : Provider {
  override fun metadata(): ProviderMetadata = METADATA

  override fun hooks(): List<Hook> = emptyList()

  override suspend fun track(msg: TrackMessage) {}

  override suspend fun identify(msg: IdentifyMessage) {}

  override suspend fun group(msg: GroupMessage) {}

  override suspend fun page(msg: PageMessage) {}

  override suspend fun alias(msg: AliasMessage) {}

  override suspend fun flush() {}

  override suspend fun shutdown() {}

  private companion object {
    val METADATA = ProviderMetadata(name = "noop", version = "0.1.0")
  }
}
