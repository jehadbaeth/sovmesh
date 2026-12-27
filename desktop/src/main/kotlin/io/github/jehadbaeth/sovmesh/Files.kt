package io.github.jehadbaeth.sovmesh

import java.awt.FileDialog
import java.awt.Frame
import java.io.File
import java.io.IOException
import java.nio.channels.FileChannel
import java.nio.file.FileAlreadyExistsException
import java.nio.file.Files
import java.nio.file.StandardOpenOption.READ

// The service keeps received files, because it may not write into the folders of
// a person. This app takes them out and puts them into Downloads.

/** Blocks until the file has arrived. It goes on after interruptions, and stops when [stopped] says so. */
fun Service.sendFile(to: String, file: File, stopped: () -> Boolean = { false }) {
    val query = "/send?to=${enc(to)}&name=${enc(file.name)}&size=${file.length()}&mtime=${file.lastModified() / 1000}"
    var at = -1L
    var fails = 0
    while (true) {
        try {
            val offset = ask("GET", query).trim().toLong()
            if (offset > at) { at = offset; fails = 0 }
            FileChannel.open(file.toPath(), READ).use { c ->
                c.position(offset)
                push("$query&offset=$offset", c, file.length() - offset, stopped)
            }
            return
        } catch (e: IOException) {
            if (stopped()) throw ServiceError("Stopped")
            if (++fails >= 4 || e.message.orEmpty().contains("newer version")) throw e
            Thread.sleep(fails * 2000L)
        }
    }
}

/** Puts a received file into [folder] under a name that is free, and takes it from the service. */
fun Service.saveFile(t: Transfer, folder: File): File {
    folder.mkdirs()
    val part = File(folder, ".sovmesh-${t.id}.part")
    try {
        part.outputStream().use { pull("/files/${t.id}", it) }
        if (part.length() != t.size) throw ServiceError("${t.name} did not arrive completely")
        // Windows then warns before it starts a program from elsewhere.
        if (WINDOWS) runCatching { File(part.path + ":Zone.Identifier").writeText("[ZoneTransfer]\r\nZoneId=3\r\n") }
        val to = place(part, folder, t.name)
        forget(t.id)
        return to
    } finally {
        part.delete()
    }
}

/** photo.jpg, photo (1).jpg and so on. Never replaces a file. */
private fun place(from: File, folder: File, name: String): File {
    val dot = name.lastIndexOf('.').takeIf { it > 0 } ?: name.length
    for (i in 0..999) {
        val to = File(folder, if (i == 0) name else name.substring(0, dot) + " ($i)" + name.substring(dot))
        try {
            return Files.move(from.toPath(), to.toPath()).toFile()
        } catch (_: FileAlreadyExistsException) {}
    }
    throw ServiceError("There are too many files called $name")
}

/** The usual window of the system for choosing files. */
fun chooseFiles(): List<File> = FileDialog(null as Frame?, t("Send files"), FileDialog.LOAD).run {
    isMultipleMode = true
    isVisible = true
    files.toList().also { dispose() }
}
