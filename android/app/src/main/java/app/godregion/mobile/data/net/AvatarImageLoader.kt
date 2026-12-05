package app.godregion.mobile.data.net

import coil3.ImageLoader
import coil3.PlatformContext
import coil3.SingletonImageLoader
import coil3.disk.DiskCache
import coil3.disk.directory
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import okhttp3.Interceptor
import okhttp3.Response
import java.io.File

/**
 * The image loader used for member avatars.
 *
 * Avatars live behind the same authenticated endpoint as every other file, so
 * the loader has to sign its requests: without the header the server answers
 * 404 and every picture would quietly fall back to the drawn initial. The
 * bearer token is read per request rather than captured once, so a refreshed
 * token takes effect without rebuilding the loader.
 */
object AvatarImageLoader : SingletonImageLoader.Factory {

    /**
     * Installs this loader as the process-wide default.
     *
     * Called once at startup, before any avatar is drawn.
     */
    fun install() {
        SingletonImageLoader.setSafe(AvatarImageLoader)
    }

    override fun newImageLoader(context: PlatformContext): ImageLoader {
        val container = AppGraph.require()
        val client = container.api.httpClient().newBuilder()
            .addInterceptor(BearerInterceptor(container.session))
            .build()

        return ImageLoader.Builder(context)
            .components { add(OkHttpNetworkFetcherFactory(callFactory = { client })) }
            // The disk cache is what keeps a four-person app from re-fetching
            // the same few pictures on every screen change.
            .diskCache {
                DiskCache.Builder()
                    .directory(File(context.cacheDir, "avatar_images"))
                    .maxSizeBytes(32L * 1024 * 1024)
                    .build()
            }
            .build()
    }
}

/** Adds the current access token to every outgoing image request. */
private class BearerInterceptor(private val tokens: TokenStore) : Interceptor {
    override fun intercept(chain: Interceptor.Chain): Response {
        val token = tokens.accessToken()
        val request = if (token.isNullOrBlank()) {
            chain.request()
        } else {
            chain.request().newBuilder().header("Authorization", "Bearer $token").build()
        }
        return chain.proceed(request)
    }
}
