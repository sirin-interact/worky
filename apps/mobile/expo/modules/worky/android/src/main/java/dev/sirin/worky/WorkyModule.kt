package dev.sirin.worky

import android.app.NotificationManager
import android.content.Intent
import android.os.Build
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.functions.Coroutine
import expo.modules.kotlin.modules.ModuleDefinition
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.util.concurrent.atomic.AtomicBoolean

class WorkyModule : Module() {
    private val context get() = requireNotNull(appContext.reactContext)
    private val pairing = AtomicBoolean()

    override fun definition() = ModuleDefinition {
        Name("WorkyBridge")

        AsyncFunction("connected") { Connection.token(context).isNotEmpty() }
        AsyncFunction("pair") Coroutine { address: String, code: String ->
            withContext(Dispatchers.IO) {
                check(pairing.compareAndSet(false, true))
                try { pair(address, code) } finally { pairing.set(false) }
            }
        }
        AsyncFunction("request") Coroutine { body: String ->
            withContext(Dispatchers.IO) { request(body) }
        }
        AsyncFunction("requestMonitored") Coroutine { body: String, expected: Int ->
            val ctx = context
            require(JSONObject(body).getString("op") in setOf("send", "resumeQueue"))
            val ticket = Monitor.beginSend(ctx)
            var accepted = 0
            try {
                withContext(Dispatchers.IO) {
                    val result = request(body)
                    if (result["status"] == 200 && JSONObject(result["body"] as String).let { it.optBoolean("busy") || it.optBoolean("monitorPending") }) {
                        accepted = expected
                    }
                    result
                }
            } finally {
                Monitor.endSend(ticket, accepted)
            }
        }
        AsyncFunction("clear") { clearDevice() }
        AsyncFunction("stopMonitoring") {
            val ctx = context
            Monitor.cancelSends()
            ctx.stopService(Intent(ctx, Monitor::class.java))
            ctx.getSystemService(NotificationManager::class.java)?.apply {
                cancel(12)
                cancel(13)
            }
            Unit
        }
        AsyncFunction("report") { running: Int, waiting: Int, enabled: Boolean ->
            val ctx = context
            val service = Intent(ctx, Monitor::class.java)
            if (Connection.token(ctx).isNotEmpty()) {
                Summary.update(ctx, running, waiting)
                if (!enabled) ctx.stopService(service)
                else if (running > 0 && !Monitor.started && appContext.currentActivity != null) {
                    ctx.startForegroundService(service.putExtra("running", running).putExtra("waiting", waiting))
                }
            }
            Unit
        }
    }

    private fun clearDevice() {
        val ctx = context
        Connection.forget(ctx)
        Monitor.cancelSends()
        ctx.stopService(Intent(ctx, Monitor::class.java))
        ctx.getSystemService(NotificationManager::class.java)?.cancelAll()
        Summary.update(ctx, -1, 0)
    }

    private fun pair(address: String, code: String): String {
        val ctx = context
        check(Connection.token(ctx).isEmpty())
        require(code.matches(Regex("[0-9a-f]{32}")))
        val body = JSONObject().put("op", "pair").put("model", Build.MODEL).toString()
        val result = Connection.post(address, code, body)
        check(result.startsWith("200:")) { "PC에서 새 연결 코드를 발급하세요." }
        val key = JSONObject(result.substring(4)).getString("key")
        require(key.matches(Regex("[0-9a-f]{64}")))
        try { Connection.save(ctx, address, key) } catch (e: Exception) {
            runCatching { Connection.post(address, key, """{"op":"forget"}""") }
            throw e
        }
        return if (address.startsWith("worky:")) Routes.path() else "직접 연결"
    }

    private fun request(body: String): Map<String, Any> {
        val ctx = context
        val op = JSONObject(body).getString("op")
        require(op != "pair" && body.toByteArray().size <= 6500000)
        val (address, key) = synchronized(Connection::class.java) {
            Connection.address(ctx) to Connection.token(ctx)
        }
        val result = if (key.isEmpty()) "401:" else Connection.post(address, key, body)
        val path = if (address.startsWith("worky:")) Routes.path() else "직접 연결"
        val status = result.substringBefore(':').toInt()
        val json = result.substringAfter(':')
        synchronized(Connection::class.java) {
            check(Connection.token(ctx) == key) { "이전 연결의 응답입니다." }
            if (status == 401) clearDevice()
            if (op == "sync" && status == 200 && address.startsWith("worky:") && Connection.address(ctx) == address) {
                JSONObject(json).optJSONObject("routes")?.let { routes ->
                    val ips = routes.getJSONArray("l")
                    val hosts = (0 until ips.length()).joinToString(",") { ips.getString(it) }
                    val relay = routes.getString("r")
                    val next = address.substringBefore('|') + "|" + hosts + "|" + relay
                    if (next != address && (hosts.isNotEmpty() || relay.isNotEmpty())) {
                        Connection.save(ctx, next, key)
                    }
                }
            }
        }
        return mapOf("status" to status, "body" to json, "route" to path)
    }
}
