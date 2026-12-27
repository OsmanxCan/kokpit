package com.ocbstd.kokpit.yanki

import kotlin.math.abs

/** Makes QR codes (byte mode, error correction level L or M), after ISO/IEC 18004. */
object QrCode {
    // For each version: error correction bytes per block, number of blocks.
    private val L_BYTES = intArrayOf(
        7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28,
        28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30,
    )
    private val L_BLOCKS = intArrayOf(
        1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8,
        8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25,
    )
    private val M_BYTES = intArrayOf(
        10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
        26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
    )
    private val M_BLOCKS = intArrayOf(
        1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
        17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
    )

    /** Rows of modules, true is dark. No margin. */
    fun encode(text: String): Array<BooleanArray> {
        val data = text.toByteArray()
        // The better protected level as long as the code stays small.
        for (medium in listOf(true, false)) {
            for (version in 1..(if (medium) 6 else 40)) {
                val codewords = codewords(version, data, medium) ?: continue
                return draw(version, interleave(version, codewords, medium), medium)
            }
        }
        throw IllegalArgumentException("metin karekod için uzun")
    }

    private fun size(version: Int) = version * 4 + 17

    private fun rawBits(version: Int): Int {
        var bits = (16 * version + 128) * version + 64
        if (version >= 2) {
            val n = version / 7 + 2
            bits -= (25 * n - 10) * n - 55
            if (version >= 7) bits -= 36
        }
        return bits
    }

    private fun codewords(version: Int, data: ByteArray, medium: Boolean): ByteArray? {
        val i = version - 1
        val capacity = rawBits(version) / 8 - (if (medium) M_BYTES[i] * M_BLOCKS[i] else L_BYTES[i] * L_BLOCKS[i])
        val lengthBits = if (version < 10) 8 else 16
        if (4 + lengthBits + data.size * 8 > capacity * 8) return null
        val bits = ArrayList<Boolean>(capacity * 8)
        fun put(value: Int, n: Int) {
            for (b in n - 1 downTo 0) bits.add(value shr b and 1 != 0)
        }
        put(4, 4)
        put(data.size, lengthBits)
        data.forEach { put(it.toInt() and 0xff, 8) }
        put(0, minOf(4, capacity * 8 - bits.size))
        while (bits.size % 8 != 0) bits.add(false)
        val out = ByteArray(capacity)
        for (b in bits.indices) if (bits[b]) out[b / 8] = (out[b / 8].toInt() or (0x80 shr b % 8)).toByte()
        for ((n, p) in (bits.size / 8 until capacity).withIndex()) out[p] = (if (n % 2 == 0) 0xec else 0x11).toByte()
        return out
    }

    // ---- error correction --------------------------------------------------------------------

    private fun multiply(x: Int, y: Int): Int {
        var z = 0
        for (b in 7 downTo 0) {
            z = z shl 1 xor (z ushr 7) * 0x11d
            z = z xor (y ushr b and 1) * x
        }
        return z
    }

    private fun divisor(degree: Int): IntArray {
        val d = IntArray(degree)
        d[degree - 1] = 1
        var root = 1
        repeat(degree) {
            for (j in d.indices) {
                d[j] = multiply(d[j], root)
                if (j + 1 < d.size) d[j] = d[j] xor d[j + 1]
            }
            root = multiply(root, 2)
        }
        return d
    }

    private fun remainder(data: ByteArray, divisor: IntArray): ByteArray {
        val r = IntArray(divisor.size)
        for (b in data) {
            val factor = b.toInt() and 0xff xor r[0]
            System.arraycopy(r, 1, r, 0, r.size - 1)
            r[r.size - 1] = 0
            for (i in r.indices) r[i] = r[i] xor multiply(divisor[i], factor)
        }
        return ByteArray(r.size) { r[it].toByte() }
    }

    private fun interleave(version: Int, data: ByteArray, medium: Boolean): ByteArray {
        val blocks = (if (medium) M_BLOCKS else L_BLOCKS)[version - 1]
        val ecc = (if (medium) M_BYTES else L_BYTES)[version - 1]
        val raw = rawBits(version) / 8
        val short = blocks - raw % blocks
        val length = raw / blocks - ecc
        val divisor = divisor(ecc)
        var at = 0
        val parts = List(blocks) { b ->
            val n = length + if (b < short) 0 else 1
            val part = data.copyOfRange(at, at + n)
            at += n
            part to remainder(part, divisor)
        }
        val out = ArrayList<Byte>(raw)
        for (i in 0..length) for ((part, _) in parts) if (i < part.size) out.add(part[i])
        for (i in 0 until ecc) for ((_, check) in parts) out.add(check[i])
        return out.toByteArray()
    }

    // ---- drawing -----------------------------------------------------------------------------

    private fun draw(version: Int, codewords: ByteArray, medium: Boolean): Array<BooleanArray> {
        val size = size(version)
        val dark = Array(size) { BooleanArray(size) }
        val fixed = Array(size) { BooleanArray(size) }
        fun set(x: Int, y: Int, on: Boolean) {
            dark[y][x] = on
            fixed[y][x] = true
        }
        for (i in 0 until size) {
            set(6, i, i % 2 == 0)
            set(i, 6, i % 2 == 0)
        }
        for ((cx, cy) in listOf(3 to 3, size - 4 to 3, 3 to size - 4)) {
            for (dy in -4..4) for (dx in -4..4) {
                val far = maxOf(abs(dx), abs(dy))
                if (cx + dx in 0 until size && cy + dy in 0 until size) set(cx + dx, cy + dy, far != 2 && far != 4)
            }
        }
        val align = alignment(version)
        for (y in align) for (x in align) {
            if (x == 6 && (y == 6 || y == align.last()) || y == 6 && x == align.last()) continue
            for (dy in -2..2) for (dx in -2..2) set(x + dx, y + dy, maxOf(abs(dx), abs(dy)) != 1)
        }
        if (version >= 7) {
            var r = version
            repeat(12) { r = r shl 1 xor (r ushr 11) * 0x1f25 }
            val bits = version shl 12 or r
            for (i in 0 until 18) {
                val on = bits ushr i and 1 != 0
                set(size - 11 + i % 3, i / 3, on)
                set(i / 3, size - 11 + i % 3, on)
            }
        }
        fun format(mask: Int) {
            val data = (if (medium) 0 else 1) shl 3 or mask
            var r = data
            repeat(10) { r = r shl 1 xor (r ushr 9) * 0x537 }
            val bits = data shl 10 or r xor 0x5412
            fun bit(i: Int) = bits ushr i and 1 != 0
            for (i in 0..5) set(8, i, bit(i))
            set(8, 7, bit(6))
            set(8, 8, bit(7))
            set(7, 8, bit(8))
            for (i in 9 until 15) set(14 - i, 8, bit(i))
            for (i in 0 until 8) set(size - 1 - i, 8, bit(i))
            for (i in 8 until 15) set(8, size - 15 + i, bit(i))
            set(8, size - 8, true)
        }
        format(0) // reserves the place

        var i = 0
        var right = size - 1
        while (right >= 1) {
            if (right == 6) right = 5
            for (step in 0 until size) for (j in 0..1) {
                val x = right - j
                val y = if (right + 1 and 2 == 0) size - 1 - step else step
                if (!fixed[y][x] && i < codewords.size * 8) {
                    dark[y][x] = codewords[i / 8].toInt() ushr (7 - i % 8) and 1 != 0
                    i++
                }
            }
            right -= 2
        }

        fun apply(mask: Int) {
            for (y in 0 until size) for (x in 0 until size) {
                val flip = when (mask) {
                    0 -> (x + y) % 2
                    1 -> y % 2
                    2 -> x % 3
                    3 -> (x + y) % 3
                    4 -> (x / 3 + y / 2) % 2
                    5 -> x * y % 2 + x * y % 3
                    6 -> (x * y % 2 + x * y % 3) % 2
                    else -> ((x + y) % 2 + x * y % 3) % 2
                } == 0
                if (flip && !fixed[y][x]) dark[y][x] = !dark[y][x]
            }
        }
        val best = (0..7).minByOrNull { mask ->
            apply(mask)
            format(mask)
            penalty(dark).also { apply(mask) }
        }!!
        apply(best)
        format(best)
        return dark
    }

    private fun alignment(version: Int): List<Int> {
        if (version == 1) return emptyList()
        val n = version / 7 + 2
        val step = if (version == 32) 26 else (version * 4 + n * 2 + 1) / (n * 2 - 2) * 2
        return listOf(6) + List(n - 1) { size(version) - 7 - (n - 2 - it) * step }
    }

    /** Lower is easier to read: long runs, blocks and an uneven mix are bad. */
    private fun penalty(m: Array<BooleanArray>): Int {
        val size = m.size
        var p = 0
        for (turn in 0..1) for (a in 0 until size) {
            var run = 0
            var last: Boolean? = null
            for (b in 0 until size) {
                val v = if (turn == 0) m[a][b] else m[b][a]
                run = if (v == last) run + 1 else 1
                last = v
                if (run == 5) p += 3 else if (run > 5) p++
            }
        }
        var dark = 0
        for (y in 0 until size) for (x in 0 until size) {
            if (m[y][x]) dark++
            if (x + 1 < size && y + 1 < size && m[y][x] == m[y][x + 1] && m[y][x] == m[y + 1][x] && m[y][x] == m[y + 1][x + 1]) p += 3
        }
        return p + abs(dark * 20 - size * size * 10) / (size * size) * 10
    }
}
