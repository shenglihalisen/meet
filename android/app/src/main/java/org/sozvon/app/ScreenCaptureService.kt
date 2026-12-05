package org.sozvon.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.content.Context
import android.content.Intent
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.Build
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import org.webrtc.ScreenCapturerAndroid
import org.webrtc.VideoCapturer

/**
 * Foreground service that owns the MediaProjection for the duration of a
 * screen share.
 *
 * Android 10+ requires screen capture to run in a foreground service with a
 * persistent notification, and Android 14+ requires the service to be started
 * from inside the consent callback (handled in MainActivity). Keeping the
 * MediaProjection here also means rotating the screen or backgrounding the app
 * does not tear the capture down — the notification is the user's reminder and
 * their way to stop.
 *
 * The actual frames are read by WebRTC's ScreenCapturerAndroid, which accepts
 * the consent Intent directly and implements VideoCapturer for us.
 */
class ScreenCaptureService : Service() {

    companion object {
        private const val TAG = "ScreenCaptureService"
        private const val CHANNEL_ID = "sozvon_screen_share"
        private const val NOTIFICATION_ID = 2001

        const val ACTION_START = "org.sozvon.app.SCREEN_START"
        const val ACTION_STOP = "org.sozvon.app.SCREEN_STOP"
        const val EXTRA_RESULT_CODE = "result_code"
        const val EXTRA_DATA = "data"
        const val EXTRA_SERVER = "server"
        const val EXTRA_GROUP = "group"
        const val EXTRA_TOKEN = "token"

        /** True while a projection is live; used by the UI to reflect state. */
        @Volatile
        var isRunning = false
            private set

        fun startIntent(
            context: Context,
            resultCode: Int,
            data: Intent,
            server: String,
            group: String,
            token: String,
        ): Intent = Intent(context, ScreenCaptureService::class.java).apply {
            action = ACTION_START
            putExtra(EXTRA_RESULT_CODE, resultCode)
            putExtra(EXTRA_DATA, data)
            putExtra(EXTRA_SERVER, server)
            putExtra(EXTRA_GROUP, group)
            putExtra(EXTRA_TOKEN, token)
        }
    }

    private var projection: MediaProjection? = null
    private var publisher: WhipPublisher? = null
    private var capturer: VideoCapturer? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        createChannel()
        startForeground(NOTIFICATION_ID, notification())
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopShare()
            return START_NOT_STICKY
        }
        if (intent?.action == ACTION_START) {
            val resultCode = intent.getIntExtra(EXTRA_RESULT_CODE, 0)
            val data = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU)
                intent.getParcelableExtra(EXTRA_DATA, Intent::class.java)
            else
                @Suppress("DEPRECATION") intent.getParcelableExtra<Intent>(EXTRA_DATA)
            val server = intent.getStringExtra(EXTRA_SERVER).orEmpty()
            val group = intent.getStringExtra(EXTRA_GROUP).orEmpty()
            val token = intent.getStringExtra(EXTRA_TOKEN).orEmpty()

            if (data == null || server.isBlank() || group.isBlank() || token.isBlank()) {
                Log.e(TAG, "start request missing data/server/group/token")
                stopSelf()
                return START_NOT_STICKY
            }
            startShare(resultCode, data, server, group, token)
        }
        return START_NOT_STICKY
    }

    private fun startShare(
        resultCode: Int,
        data: Intent,
        server: String,
        group: String,
        token: String,
    ) {
        try {
            val manager = getSystemService(MediaProjectionManager::class.java)
            projection = manager.getMediaProjection(resultCode, data)
            val screen = ScreenCapturerAndroid(data, object : MediaProjection.Callback() {
                override fun onStop() {
                    Log.d(TAG, "MediaProjection stopped by system")
                    stopShare()
                }
            })
            capturer = screen
            publisher = WhipPublisher(this, server, group, token)
            CoroutineScope(Dispatchers.IO).launch {
                try {
                    publisher?.start(screen)
                    isRunning = true
                    Log.i(TAG, "screen share publishing started")
                } catch (e: Exception) {
                    Log.e(TAG, "WHIP publish failed", e)
                    stopShare()
                }
            }
        } catch (e: Exception) {
            Log.e(TAG, "screen capture failed", e)
            stopSelf()
        }
    }

    private fun stopShare() {
        isRunning = false
        publisher?.stop()
        publisher = null
        try {
            projection?.stop()
        } catch (_: Exception) { }
        projection = null
        capturer = null
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun createChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channel = NotificationChannel(
                CHANNEL_ID,
                getString(R.string.screen_share_channel),
                NotificationManager.IMPORTANCE_LOW,
            ).apply { description = getString(R.string.screen_share_channel_desc) }
            getSystemService(NotificationManager::class.java).createNotificationChannel(channel)
        }
    }

    private fun notification(): Notification =
        NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_sozvon)
            .setContentTitle(getString(R.string.screen_share_notification_title))
            .setContentText(getString(R.string.screen_share_notification_text))
            .setOngoing(true)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .build()

    override fun onDestroy() {
        stopShare()
        super.onDestroy()
    }
}
