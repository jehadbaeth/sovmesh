package io.github.jehadbaeth.homemesh

import java.io.File
import java.io.IOException
import java.net.StandardProtocolFamily
import java.net.URLEncoder
import java.net.UnixDomainSocketAddress
import java.nio.ByteBuffer
import java.nio.channels.SocketChannel

/** The service that belongs to this app. The same as Version in engine/about.go, test.sh compares them. */
const val VERSION = "0.6.0"

class ServiceError(message: String) : IOException(message)

/** The background service, reached over its local socket. All calls block. */
class Service(private val socket: String = System.getenv("HOMEMESH_SOCKET") ?: "/run/mesh/mesh.sock") {

    fun status(): Status = parseStatus(ask("GET", "/status"))
    fun ping(to: String): Pong = try {
        parsePong(ask("GET", "/ping?to=" + URLEncoder.encode(to, "UTF-8")))
    } catch (e: IOException) {
        Pong(null, false)
    }
    fun add(name: String, pin: String = ""): String = ask("POST", "/add", name, pin)
    fun remove(name: String, pin: String = "") { ask("POST", "/remove", name, pin) }
    fun rename(old: String, name: String, pin: String = "") { ask("POST", "/rename", "$old $name", pin) }
    fun askServer(yes: Boolean) { ask("POST", "/stun", if (yes) "" else "none") }
    fun setPin(pin: String) { ask("POST", "/pin", pin) }
    fun allowManaging(name: String, yes: Boolean) { ask("POST", if (yes) "/admin" else "/noadmin", name) }
    fun join(code: String) { ask("POST", "/join", code) }
    fun turn(on: Boolean) { ask("POST", if (on) "/on" else "/off") }
    fun leave() { ask("POST", "/leave") }
    fun becomeHub(port: Int, blockFrom: Int, blockTo: Int, askServer: Boolean) {
        ask("POST", "/init", """{"port":$port,"block_from":$blockFrom,"block_to":$blockTo,"stun":"${if (askServer) "" else "none"}"}""")
    }

    /** One request in HTTP 1.0, so the answer simply ends with the connection. */
    private fun ask(method: String, path: String, body: String = "", pin: String = ""): String {
        require(pin.all { it in '0'..'9' })
        val answer = SocketChannel.open(StandardProtocolFamily.UNIX).use { c ->
            c.connect(UnixDomainSocketAddress.of(socket))
            val b = body.toByteArray()
            val out = ByteBuffer.wrap("$method $path HTTP/1.0\r\nHost: mesh\r\nContent-Length: ${b.size}\r\n${if (pin.isEmpty()) "" else "Mesh-Pin: $pin\r\n"}\r\n".toByteArray() + b)
            while (out.hasRemaining()) c.write(out)
            val all = java.io.ByteArrayOutputStream()
            val buf = ByteBuffer.allocate(8192)
            while (c.read(buf) >= 0) {
                all.write(buf.array(), 0, buf.position())
                buf.clear()
            }
            all.toString(Charsets.UTF_8)
        }
        val head = answer.substringBefore("\r\n\r\n")
        val text = answer.substringAfter("\r\n\r\n", "")
        if (head.split(" ").getOrNull(1) != "200") throw ServiceError(text.trim().ifEmpty { "The service gave no answer" })
        return text
    }

    companion object {
        private const val INSTALLED = "/usr/local/bin/mesh"
        val installed get() = File(INSTALLED).exists()

        /** The program that came with this app, or the installed one. */
        private val bundled: String
            get() = System.getProperty("compose.application.resources.dir")?.let { File(it, "mesh") }?.takeIf { it.exists() }?.path ?: INSTALLED

        /** Runs with root rights. The system asks for the password, this app never sees it. */
        private fun asRoot(vararg command: String) {
            val p = try {
                ProcessBuilder("pkexec", *command).redirectErrorStream(true).start()
            } catch (e: IOException) {
                throw ServiceError("This needs a password window, but pkexec is missing. In a terminal: sudo " + command.joinToString(" "))
            }
            val out = p.inputStream.bufferedReader().readText()
            when (p.waitFor()) {
                0 -> {}
                126 -> throw ServiceError("Cancelled, nothing was changed.")
                127 -> throw ServiceError("The password was not accepted, or no password window could open. In a terminal: sudo " + command.joinToString(" "))
                else -> throw ServiceError(out.trim().lines().last())
            }
        }

        private val user: String get() = System.getProperty("user.name")

        fun install(incoming: Boolean) =
            asRoot(*listOfNotNull(bundled, "install", "-manager", user, if (incoming) "-allow-incoming" else null).toTypedArray())

        /** Also brings an older service up to date. It does not touch the firewall. */
        fun allowMe(version: String) = if (version == VERSION) asRoot(INSTALLED, "allow", user) else install(false)
    }
}
