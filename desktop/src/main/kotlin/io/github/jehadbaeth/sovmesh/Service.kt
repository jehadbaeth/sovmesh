package io.github.jehadbaeth.sovmesh

import java.io.File
import java.io.IOException
import java.io.OutputStream
import java.net.StandardProtocolFamily
import java.net.UnixDomainSocketAddress
import java.nio.ByteBuffer
import java.nio.channels.FileChannel
import java.nio.channels.SocketChannel
import java.util.Base64

/** The service that belongs to this app. The same as Version in engine/about.go, test.sh compares them. */
const val VERSION = "0.16.0"

val WINDOWS = System.getProperty("os.name").startsWith("Windows")
val MAC = System.getProperty("os.name").startsWith("Mac")
private val DATA = File(System.getenv("ProgramData") ?: "C:\\ProgramData", "sovmesh")
private val SOCKET = if (WINDOWS) File(DATA, "run\\mesh.sock").path else if (MAC) "/var/run/sovmesh/mesh.sock" else "/run/mesh/mesh.sock"

class ServiceError(message: String) : IOException(message)

/** The background service, reached over its local socket. All calls block. */
class Service(private val socket: String = System.getenv("SOVMESH_SOCKET") ?: SOCKET) : Api {

    fun join(code: String) { ask("POST", "/join", code) }
    fun turn(on: Boolean) { ask("POST", if (on) "/on" else "/off") }
    fun leave() { ask("POST", "/leave") }
    fun becomeHub(port: Int, blockFrom: Int, blockTo: Int, askServer: Boolean) {
        ask("POST", "/init", """{"port":$port,"block_from":$blockFrom,"block_to":$blockTo,"stun":"${if (askServer) "" else "none"}"}""")
    }

    private fun <T> connect(use: (SocketChannel) -> T): T = SocketChannel.open(StandardProtocolFamily.UNIX).use { c ->
        c.connect(UnixDomainSocketAddress.of(socket))
        use(c)
    }

    private fun SocketChannel.head(method: String, path: String, length: Long, pin: String = "") =
        all(ByteBuffer.wrap("$method $path HTTP/1.0\r\nHost: mesh\r\nContent-Length: $length\r\n${if (pin.isEmpty()) "" else "Mesh-Pin: $pin\r\n"}${ticket()}\r\n".toByteArray()))

    /** On Windows the service gives a ticket to know for certain who we are, see ticket_windows.go. */
    private fun ticket(): String {
        val pipe = File("$socket.who")
        if (!WINDOWS || !pipe.exists()) return ""
        repeat(40) {
            try {
                java.io.RandomAccessFile(pipe.readText(), "rw").use { p ->
                    p.write('?'.code)
                    return "Mesh-Ticket: " + ByteArray(32).also(p::readFully).decodeToString() + "\r\n"
                }
            } catch (_: IOException) { Thread.sleep(25) } // all are busy, or the service starts again
        }
        return ""
    }

    private fun SocketChannel.all(b: ByteBuffer) { while (b.hasRemaining()) write(b) }

    /** Reads the answer. What comes after its head goes to [to], if it is a good one. */
    private fun SocketChannel.answer(to: (ByteBuffer) -> Unit) {
        val start = java.io.ByteArrayOutputStream()
        val buf = ByteBuffer.allocate(64 shl 10)
        var good: Boolean? = null
        // The service tells the length. Waiting for the end of the connection is not
        // enough: Windows sometimes swallows it, and we would wait for ever.
        var left = Long.MAX_VALUE
        while (left > 0 && read(buf) >= 0) {
            buf.flip()
            if (good != null) left -= buf.limit()
            if (good == true) to(buf) else start.write(buf.array(), 0, buf.limit())
            buf.clear()
            if (good != null) continue
            val end = start.toString(Charsets.ISO_8859_1).indexOf("\r\n\r\n")
            if (end < 0) continue
            good = start.toString(Charsets.ISO_8859_1).split(" ").getOrNull(1) == "200"
            val rest = start.toByteArray().copyOfRange(end + 4, start.size())
            Regex("(?i)\\r\\ncontent-length: *(\\d+)").find(start.toString(Charsets.ISO_8859_1).take(end))?.let { left = it.groupValues[1].toLong() - rest.size }
            start.reset()
            if (good == true) to(ByteBuffer.wrap(rest)) else start.write(rest)
        }
        if (good == true && left > 0 && left < Long.MAX_VALUE / 2) throw ServiceError("The connection to the service broke off")
        if (good != true) throw ServiceError(start.toString(Charsets.UTF_8).trim().ifEmpty { mark("The service gave no answer") })
    }

    /** One request in HTTP 1.0, so the answer simply ends with the connection. */
    override fun ask(method: String, path: String, body: String, pin: String): String = connect { c ->
        require(pin.all { it in '0'..'9' })
        val b = body.toByteArray()
        c.head(method, path, b.size.toLong(), pin)
        c.all(ByteBuffer.wrap(b))
        val out = java.io.ByteArrayOutputStream()
        c.answer { out.write(it.array(), it.position(), it.remaining()) }
        out.toString(Charsets.UTF_8)
    }

    /** Sends a part of a file. */
    fun push(path: String, from: FileChannel, length: Long, stopped: () -> Boolean) = connect { c ->
        c.head("POST", path, length)
        val buf = ByteBuffer.allocate(256 shl 10)
        var left = length
        try {
            while (left > 0) {
                if (stopped()) throw ServiceError("Stopped")
                buf.clear().limit(minOf(left, buf.capacity().toLong()).toInt())
                if (from.read(buf) <= 0) throw ServiceError("The file has become shorter")
                left -= buf.position()
                c.all(buf.flip())
            }
        } catch (e: ServiceError) {
            throw e
        } catch (e: IOException) {
            c.answer {} // it usually says why it has stopped
            throw e
        }
        c.answer {}
    }

    /** Takes the content of an answer as it comes. */
    fun pull(path: String, to: OutputStream) = connect { c ->
        c.head("GET", path, 0)
        c.answer { to.write(it.array(), it.position(), it.remaining()) }
    }

    companion object {
        private val INSTALLED = if (MAC) "/Library/Application Support/sovmesh/bin/mesh" else "/usr/local/bin/mesh"
        val installed get() = if (WINDOWS) File(SOCKET).parentFile.exists() else File(INSTALLED).exists()

        /** The program that came with this app, or the installed one. */
        private val bundled: String
            get() = System.getProperty("compose.application.resources.dir")?.let { File(it, if (WINDOWS) "mesh.exe" else "mesh") }?.takeIf { it.exists() }?.path ?: INSTALLED

        /** The version of the program next to this app. It differs from ours after an update has replaced the app. */
        fun bundledVersion(): String = try {
            val p = ProcessBuilder(bundled, "version").redirectError(ProcessBuilder.Redirect.DISCARD).start()
            p.outputStream.close()
            p.inputStream.bufferedReader().readText().trim()
        } catch (e: IOException) { "" }

        /** Runs with root rights. The system asks for the password, this app never sees it. */
        private fun asRoot(vararg command: String) {
            if (WINDOWS) return asAdministrator(*command)
            if (MAC) return asMacAdministrator(*command)
            val p = try {
                ProcessBuilder("pkexec", *command).redirectErrorStream(true).start()
            } catch (e: IOException) {
                throw ServiceError("This needs a password window, but pkexec is missing. In a terminal: sudo ${command.joinToString(" ")}")
            }
            val out = p.inputStream.bufferedReader().readText()
            when (p.waitFor()) {
                0 -> {}
                126 -> throw ServiceError("Cancelled, nothing was changed.")
                127 -> throw ServiceError("The password was not accepted, or no password window could open. In a terminal: sudo ${command.joinToString(" ")}")
                else -> throw ServiceError(out.trim().lines().last())
            }
        }

        /** macOS asks in its own window. The words go in as arguments, never as a part of the script. */
        private fun asMacAdministrator(vararg command: String) {
            val script = listOf("on run argv", "set c to \"\"", "repeat with a in argv", "set c to c & quoted form of (a as text) & \" \"", "end repeat",
                "do shell script c with prompt \"sovmesh sets up its background service.\" with administrator privileges", "end run")
            val p = ProcessBuilder(listOf("/usr/bin/osascript") + script.flatMap { listOf("-e", it) } + command).redirectErrorStream(true).start()
            val out = p.inputStream.bufferedReader().readText().trim()
            if (p.waitFor() == 0) return
            throw ServiceError(if ("-128" in out) "Cancelled, nothing was changed." else out.lines().last().substringAfter("execution error: "))
        }

        /** Windows asks in its own window. The words after the program must not need quotes. */
        private fun asAdministrator(vararg command: String) {
            fun quoted(s: String) = "'" + s.replace("'", "''") + "'"
            val script = "try { \$p = Start-Process -FilePath ${quoted(command[0])} -ArgumentList ${command.drop(1).joinToString(",", transform = ::quoted)} " +
                "-Verb RunAs -WindowStyle Hidden -Wait -PassThru; exit \$p.ExitCode } catch { exit 126 }"
            val code = Base64.getEncoder().encodeToString(script.toByteArray(Charsets.UTF_16LE))
            val p = ProcessBuilder(system("WindowsPowerShell\\v1.0\\powershell.exe"), "-NoProfile", "-NonInteractive", "-EncodedCommand", code)
                .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start()
            when (p.waitFor()) {
                0 -> {}
                126 -> throw ServiceError("Cancelled, nothing was changed.")
                else -> throw ServiceError("That did not work. The file ${File(DATA, "state\\mesh.log")} may say why.")
            }
        }

        /** With the full path, so that no other program of this name is started. */
        fun system(program: String) = File(System.getenv("SystemRoot") ?: "C:\\Windows", "System32\\$program").path

        /** The name on Linux. On Windows the SID, because names can contain anything. */
        private val user: String
            get() = if (!WINDOWS) System.getProperty("user.name") else {
                val out = ProcessBuilder(system("whoami.exe"), "/user", "/fo", "csv", "/nh").start().inputStream.bufferedReader().readText()
                Regex("S-1-[0-9-]+").findAll(out).lastOrNull()?.value ?: throw ServiceError("Windows does not tell who you are")
            }

        fun install(incoming: Boolean) =
            asRoot(*listOfNotNull(bundled, "install", "-manager", user, if (incoming) "-allow-incoming" else null).toTypedArray())

        /** Also brings an older service up to date. It does not touch the firewall. */
        fun allowMe(version: String) = if (version == VERSION) asRoot(if (WINDOWS) bundled else INSTALLED, "allow", user) else install(false)
    }
}
