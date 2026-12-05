package org.sozvon.app

import android.content.Context
import android.util.Log
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.webrtc.*
import java.io.BufferedReader
import java.io.InputStreamReader
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Publishes a video track to a Sozvon/Galène room over WHIP
 * (WebRTC-HTTP Ingestion Protocol, draft-ietf-wish-whip).
 *
 * WHIP is deliberately small: POST an SDP offer to /group/<name>/.whip with a
 * Bearer token, read the SDP answer, PATCH trickle ICE candidates to the
 * Location URL, DELETE that URL to stop. That is the whole protocol. Using it
 * means the screen share is an ordinary virtual participant in the room — the
 * server and web client need no changes, and the same path is already used by
 * OBS.
 */
class WhipPublisher(
    private val context: Context,
    private val serverUrl: String,
    private val group: String,
    private val token: String,
) {

    companion object {
        private const val TAG = "WhipPublisher"
        private const val TIMEOUT_S = 20L
        private const val VIDEO_WIDTH = 1280
        private const val VIDEO_HEIGHT = 720
        private const val VIDEO_FPS = 30
    }

    private var factory: PeerConnectionFactory? = null
    private var peer: PeerConnection? = null
    private var sender: RtpSender? = null
    private var videoSource: VideoSource? = null
    private var capturer: VideoCapturer? = null
    private var resourceUrl: String? = null
    private var eTag: String? = null
    private var stopped = false

    /** SDP observer that blocks until its callback fires, with a timeout. */
    private class WaitSdp : SdpObserver {
        val done = CountDownLatch(1)
        var sdp: SessionDescription? = null
        var error: String? = null

        override fun onCreateSuccess(p0: SessionDescription?) { sdp = p0; done.countDown() }
        override fun onCreateFailure(p0: String?) { error = p0; done.countDown() }
        override fun onSetSuccess() { done.countDown() }
        override fun onSetFailure(p0: String?) { error = p0; done.countDown() }

        fun await(): SessionDescription? {
            if (!done.await(TIMEOUT_S, TimeUnit.SECONDS))
                throw IllegalStateException("WebRTC SDP callback timeout")
            error?.let { throw IllegalStateException(it) }
            return sdp
        }

        fun awaitSet() {
            if (!done.await(TIMEOUT_S, TimeUnit.SECONDS))
                throw IllegalStateException("WebRTC setDescription timeout")
            error?.let { throw IllegalStateException(it) }
        }
    }

    /**
     * Build the peer connection, attach [screenCapturer], and finish the WHIP
     * handshake. suspends until the SDP answer is applied.
     */
    suspend fun start(screenCapturer: VideoCapturer) = withContext(Dispatchers.IO) {
        check(!stopped) { "publisher already stopped" }
        capturer = screenCapturer

        PeerConnectionFactory.initialize(
            PeerConnectionFactory.InitializationOptions.builder(context)
                .setEnableInternalTracer(false)
                .createInitializationOptions()
        )
        val encoderFactory = DefaultVideoEncoderFactory(null, false, false)
        val decoderFactory = DefaultVideoDecoderFactory(null)
        val f = PeerConnectionFactory.builder()
            .setOptions(PeerConnectionFactory.Options())
            .setVideoEncoderFactory(encoderFactory)
            .setVideoDecoderFactory(decoderFactory)
            .createPeerConnectionFactory()
        factory = f

        val helper = SurfaceTextureHelper.create("ScreenCaptureThread", null)
        val source = f.createVideoSource(screenCapturer.isScreencast)
        videoSource = source
        val track = f.createVideoTrack("screen", source)
        screenCapturer.initialize(helper, context, source.capturerObserver)
        screenCapturer.startCapture(VIDEO_WIDTH, VIDEO_HEIGHT, VIDEO_FPS)

        val config = PeerConnection.RTCConfiguration(emptyList()).apply {
            sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
            bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE
        }
        val pc: PeerConnection = f.createPeerConnection(config, object : PeerConnection.Observer {
            override fun onSignalingChange(p0: PeerConnection.SignalingState?) {}
            override fun onIceConnectionChange(p0: PeerConnection.IceConnectionState?) {
                Log.d(TAG, "ICE: $p0")
            }
            override fun onIceConnectionReceivingChange(p0: Boolean) {}
            override fun onIceGatheringChange(p0: PeerConnection.IceGatheringState?) {}
            override fun onIceCandidate(c: IceCandidate?) { c?.let { patch(it) } }
            override fun onIceCandidatesRemoved(p0: Array<out IceCandidate>?) {}
            override fun onAddStream(p0: MediaStream?) {}
            override fun onRemoveStream(p0: MediaStream?) {}
            override fun onDataChannel(p0: DataChannel?) {}
            override fun onRenegotiationNeeded() {}
            override fun onAddTrack(p0: RtpReceiver?, p1: Array<out MediaStream>?) {}
        }) ?: throw IllegalStateException("createPeerConnection returned null")
        peer = pc
        sender = pc.addTrack(track, listOf("screen"))

        val constraints = MediaConstraints().apply {
            mandatory.add(MediaConstraints.KeyValuePair("OfferToReceiveAudio", "false"))
            mandatory.add(MediaConstraints.KeyValuePair("OfferToReceiveVideo", "false"))
        }
        val offerWait = WaitSdp().also { pc.createOffer(it, constraints) }
        val offer = offerWait.await()
            ?: throw IllegalStateException("no SDP offer")

        val setLocal = WaitSdp().also { pc.setLocalDescription(it, offer) }
        setLocal.awaitSet()

        // Offer untouched. WebRTC advertises H.264 among the video codecs,
        // and the server negotiates against the room's configured codec list
        // (h264 + opus for a WHIP room). Rewriting the m-line by hand would
        // leave dangling rtpmap lines and produce an invalid SDP.
        val session = postOffer(offer.description)
        resourceUrl = session.location
        eTag = session.etag

        val answer = SessionDescription(SessionDescription.Type.ANSWER, session.sdp)
        val setRemote = WaitSdp().also { pc.setRemoteDescription(it, answer) }
        setRemote.awaitSet()
        Log.i(TAG, "WHIP session established: ${session.location}")
    }

    private data class WhipSession(val location: String, val etag: String?, val sdp: String)

    /** POST the SDP offer; 201 Created carries the answer and session URL. */
    private fun postOffer(sdp: String): WhipSession {
        val endpoint = serverUrl.trimEnd('/') + "/group/$group/.whip"
        val conn = URL(endpoint).openConnection() as HttpURLConnection
        conn.requestMethod = "POST"
        conn.doOutput = true
        conn.setRequestProperty("Content-Type", "application/sdp")
        conn.setRequestProperty("Authorization", "Bearer $token")
        conn.outputStream.use { it.write(sdp.toByteArray(Charsets.UTF_8)) }
        val code = conn.responseCode
        val body = conn.inputStream?.bufferedReader()?.use { it.readText() }
            ?: conn.errorStream?.bufferedReader()?.use { it.readText() }.orEmpty()
        val location = conn.getHeaderField("Location")
            ?: throw IllegalStateException("WHIP POST $code: no Location header")
        if (code != HttpURLConnection.HTTP_CREATED)
            throw IllegalStateException("WHIP POST $code: $body")
        return WhipSession(
            location = if (location.startsWith("http")) location else serverUrl.trimEnd('/') + location,
            etag = conn.getHeaderField("ETag"),
            sdp = body,
        )
    }

    /** PATCH a trickle ICE candidate to the session resource. */
    private fun patch(candidate: IceCandidate) {
        val url = resourceUrl ?: return
        try {
            val body = "v=0\r\no=- 0 0 IN IP4 0.0.0.0\r\ns=-\r\nt=0 0\r\n" +
                "a=mid:0\r\na=candidate:${candidate.sdp}\r\n"
            val conn = URL(url).openConnection() as HttpURLConnection
            conn.requestMethod = "PATCH"
            conn.doOutput = true
            conn.setRequestProperty("Content-Type", "application/trickle-ice-sdpfrag")
            conn.setRequestProperty("Authorization", "Bearer $token")
            eTag?.let { conn.setRequestProperty("If-Match", it) }
            conn.outputStream.use { it.write(body.toByteArray(Charsets.UTF_8)) }
            Log.d(TAG, "ICE PATCH ${conn.responseCode}")
            conn.disconnect()
        } catch (e: Exception) {
            Log.w(TAG, "ICE PATCH failed", e)
        }
    }

    /** DELETE the session and release all WebRTC resources. */
    fun stop() {
        if (stopped) return
        stopped = true
        resourceUrl?.let { url ->
            try {
                val conn = URL(url).openConnection() as HttpURLConnection
                conn.requestMethod = "DELETE"
                conn.setRequestProperty("Authorization", "Bearer $token")
                eTag?.let { conn.setRequestProperty("If-Match", it) }
                Log.d(TAG, "WHIP DELETE ${conn.responseCode}")
                conn.disconnect()
            } catch (e: Exception) {
                Log.w(TAG, "WHIP DELETE failed", e)
            }
        }
        try {
            sender?.let { peer?.removeTrack(it) }
            capturer?.stopCapture()
            capturer?.dispose()
            peer?.close()
            videoSource?.dispose()
            factory?.dispose()
        } catch (e: Exception) {
            Log.w(TAG, "teardown error", e)
        }
        sender = null
        capturer = null
        peer = null
        videoSource = null
        factory = null
        resourceUrl = null
    }
}
