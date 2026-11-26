package poc

import org.postgresql.util.PSQLException
import java.net.URI
import java.net.http.HttpClient
import java.net.http.HttpRequest
import java.net.http.HttpResponse
import java.sql.Connection
import java.sql.DriverManager
import java.time.Duration
import java.time.OffsetDateTime
import java.time.temporal.ChronoUnit

// One value class per personal kind. toString() masks, the raw value needs reveal().
@JvmInline value class PersonalName(private val v: String) { override fun toString() = "***"; fun reveal() = v }
@JvmInline value class PersonalEmailEncrypted(private val v: ByteArray) { override fun toString() = "***"; fun reveal() = v }
@JvmInline value class PersonalPhoneEncrypted(private val v: ByteArray) { override fun toString() = "***"; fun reveal() = v }
@JvmInline value class PersonalFreeText(private val v: String) { override fun toString() = "***"; fun reveal() = v }
@JvmInline value class PersonalNationalIdEncrypted(private val v: ByteArray) { override fun toString() = "***"; fun reveal() = v }
@JvmInline value class PersonalActorRef(private val v: Long) { override fun toString() = "***"; fun reveal() = v }

data class ContactPerson(
    val id: Long,
    val customerId: Long,
    val fullName: PersonalName,
    val email: PersonalEmailEncrypted?,
    val phone: PersonalPhoneEncrypted?,
    val notes: PersonalFreeText?,
)

data class InventoryRow(val table: String, val column: String, val kind: String, val subject: String, val retention: String)

fun env(k: String, def: String) = System.getenv(k)?.takeIf { it.isNotEmpty() } ?: def

fun connect(): Connection = DriverManager.getConnection(
    env("JDBC_URL", "jdbc:postgresql://localhost:55439/gdpr_poc"),
    env("DB_USER", "poc_app"),
    env("DB_PASSWORD", "local_dummy_app"),
)

class KeyService(private val url: String) {
    private val timeout = Duration.ofSeconds(5)
    // HTTP/1.1: the default would offer an HTTP/2 upgrade on a plain-http connection.
    private val http = HttpClient.newBuilder().version(HttpClient.Version.HTTP_1_1).connectTimeout(timeout).build()

    private fun send(path: String, req: HttpRequest.Builder.() -> Unit = {}): ByteArray {
        val res = http.send(
            HttpRequest.newBuilder(URI.create(url + path)).timeout(timeout).apply(req).build(),
            HttpResponse.BodyHandlers.ofByteArray(),
        )
        if (res.statusCode() != 200) error("key service $path: ${res.statusCode()} ${String(res.body()).trim()}")
        return res.body()
    }

    fun encrypt(kind: String, clear: ByteArray) = send("/encrypt/$kind") { POST(HttpRequest.BodyPublishers.ofByteArray(clear)) }
    fun decrypt(kind: String, sealed: ByteArray) = send("/decrypt/$kind") { POST(HttpRequest.BodyPublishers.ofByteArray(sealed)) }

    // Each /stats line is "kind encrypts decrypts".
    fun decrypts(): Long = String(send("/stats")).lines().filter { it.isNotBlank() }.sumOf { it.split(" ")[2].toLong() }
}

fun heading(s: String) = println("\n===== $s =====")

// 1. inventory, read from the catalogue only
fun inventory(c: Connection): List<InventoryRow> =
    c.createStatement().use { st ->
        st.executeQuery(
            "SELECT table_name, column_name, kind, coalesce(subject,''), coalesce(retention,'') " +
                "FROM personal_data_inventory ORDER BY 1, 2"
        ).use { rs ->
            buildList { while (rs.next()) add(InventoryRow(rs.getString(1), rs.getString(2), rs.getString(3), rs.getString(4), rs.getString(5))) }
        }
    }

// What JDBC says about domain columns, from the result set and from DatabaseMetaData.
fun jdbcMetadata(c: Connection) {
    val cols = listOf(
        "contact_person" to "email_enc", "technician" to "national_id_enc",
        "work_order" to "extra", "work_order" to "created_by", "customer" to "name",
    )
    println("ResultSetMetaData (SELECT of the column):")
    for ((t, col) in cols) {
        c.createStatement().use { st ->
            st.executeQuery("SELECT $col FROM $t LIMIT 1").use { rs ->
                val m = rs.metaData
                println("  %-30s getColumnTypeName=%-8s getColumnType=%-6d getColumnClassName=%s".format("$t.$col", m.getColumnTypeName(1), m.getColumnType(1), m.getColumnClassName(1)))
            }
        }
    }
    println("DatabaseMetaData.getColumns:")
    for ((t, col) in cols) {
        c.metaData.getColumns(null, "field_service", t, col).use { rs ->
            while (rs.next())
                println("  %-30s TYPE_NAME=%-34s DATA_TYPE=%-6d SOURCE_DATA_TYPE=%s".format("$t.$col", rs.getString("TYPE_NAME"), rs.getInt("DATA_TYPE"), rs.getObject("SOURCE_DATA_TYPE")))
        }
    }
}

// 2. write and read a domain column through JDBC; rolled back afterwards
fun roundTrip(c: Connection, keys: KeyService) {
    c.autoCommit = false
    try {
        val email = "pat.kotlin@example.invalid"
        val id = c.prepareStatement(
            "INSERT INTO contact_person (customer_id, full_name, email_enc, phone_enc, notes) VALUES (?, ?, ?, ?, ?) RETURNING id"
        ).use { ps ->
            ps.setLong(1, 1)
            ps.setString(2, PersonalName("Pat Kotlin").reveal())
            ps.setBytes(3, PersonalEmailEncrypted(keys.encrypt("email", email.toByteArray())).reveal())
            ps.setBytes(4, PersonalPhoneEncrypted(keys.encrypt("phone", "+00 555 0198".toByteArray())).reveal())
            ps.setString(5, PersonalFreeText("written by the Kotlin demo").reveal())
            ps.executeQuery().use { it.next(); it.getLong(1) }
        }
        val back = c.prepareStatement("SELECT id, customer_id, full_name, email_enc, phone_enc, notes FROM contact_person WHERE id = ?").use { ps ->
            ps.setLong(1, id)
            ps.executeQuery().use { rs ->
                rs.next()
                ContactPerson(rs.getLong(1), rs.getLong(2), PersonalName(rs.getString(3)),
                    rs.getBytes(4)?.let(::PersonalEmailEncrypted), rs.getBytes(5)?.let(::PersonalPhoneEncrypted), rs.getString(6)?.let(::PersonalFreeText))
            }
        }
        println("read back, printed with toString(): $back")
        println("decrypted email equals the input: ${String(keys.decrypt("email", back.email!!.reveal())) == email}")

        val nid = keys.encrypt("national_id", "FAKE-ID-0901".toByteArray())
        c.prepareStatement("INSERT INTO technician (employee_code, full_name, national_id_enc) VALUES ('T-901', 'Lee Kotlin', ?) RETURNING national_id_enc").use { ps ->
            ps.setBytes(1, nid)
            ps.executeQuery().use { rs ->
                rs.next()
                val got = PersonalNationalIdEncrypted(rs.getBytes(1))
                println("bytea domain column: printed $got, bytes survived: ${got.reveal().contentEquals(nid)}")
            }
        }
        println("(the transaction is rolled back, the sample data is unchanged)")
    } finally {
        c.rollback()
        c.autoCommit = true
    }
}

// 3. hook driven by the marks: the log helper names no column
fun maskedLogging(c: Connection) {
    val marked = inventory(c).map { "${it.table}.${it.column}" }.toSet()
    c.createStatement().use { st ->
        st.executeQuery("SELECT * FROM contact_person ORDER BY id LIMIT 1").use { rs ->
            rs.next()
            val m = rs.metaData
            val row = (1..m.columnCount).associate { i ->
                val name = m.getColumnName(i)
                name to if ("contact_person.$name" in marked && rs.getObject(i) != null) "***" else rs.getObject(i)
            }
            println("catalogue-driven mask: $row")
        }
    }
}

// 4a. everything we hold about one person, statements generated from the catalogue
fun personReport(c: Connection, rootTable: String, id: Long) {
    val cols = inventory(c).groupBy({ it.table }, { it.column })
    val targets = mutableListOf(rootTable to "id")
    c.prepareStatement(
        """SELECT c.relname, a.attname FROM pg_constraint k
           JOIN pg_class c ON c.oid = k.conrelid
           JOIN pg_class r ON r.oid = k.confrelid AND r.relname = ?
           JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'field_service'
           JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = k.conkey[1]
           WHERE k.contype = 'f' ORDER BY 1"""
    ).use { ps ->
        ps.setString(1, rootTable)
        ps.executeQuery().use { rs -> while (rs.next()) targets += rs.getString(1) to rs.getString(2) }
    }
    println("everything we hold about $rootTable id=$id (statements are generated from the catalogue)")
    for ((table, where) in targets) {
        val list = cols[table] ?: continue
        val sql = "SELECT id, ${list.joinToString(", ") { "\"$it\"" }} FROM \"$table\" WHERE \"$where\" = ?"
        c.prepareStatement(sql).use { ps ->
            ps.setLong(1, id)
            ps.executeQuery().use { rs ->
                var n = 0
                while (rs.next()) n++
                println("  $sql   -- ?=$id\n    -> $n row(s)")
            }
        }
    }
}

// 4b. columns past the retention in their mark (age clock: created_at of the same table)
fun deletionDue(c: Connection) {
    val re = Regex("^(\\d+)([dmy])$")
    var any = false
    for (r in inventory(c)) {
        val m = re.matchEntire(r.retention) ?: error("retention '${r.retention}' of ${r.table}.${r.column} is not <n>d|m|y")
        val unit = mapOf("d" to "days", "m" to "months", "y" to "years").getValue(m.groupValues[2])
        val iv = "${m.groupValues[1]} $unit"
        val count = "SELECT count(*) FROM \"${r.table}\" WHERE \"${r.column}\" IS NOT NULL AND created_at < now() - interval '$iv'"
        val n = c.createStatement().use { st -> st.executeQuery(count).use { it.next(); it.getLong(1) } }
        if (n > 0) {
            any = true
            println("$n row(s) past retention ${r.retention}: ${r.table}.${r.column}\n    count: $count\n    would run: UPDATE \"${r.table}\" SET \"${r.column}\" = NULL WHERE created_at < now() - interval '$iv'")
        }
    }
    println(if (any) "(only the counts were executed; nothing is erased)" else "nothing is past its retention")
}

// 5. only whether a value is on file is selected, so no ciphertext leaves the database
fun maskedRead(c: Connection, keys: KeyService) {
    val before = keys.decrypts()
    c.createStatement().use { st ->
        st.executeQuery(
            "SELECT id, CASE WHEN email_enc IS NULL THEN '-' ELSE '***' END, " +
                "CASE WHEN phone_enc IS NULL THEN '-' ELSE '***' END FROM contact_person ORDER BY id"
        ).use { rs ->
            println("%-4s %-6s %s".format("id", "email", "phone"))
            while (rs.next()) println("%-4d %-6s %s".format(rs.getLong(1), rs.getString(2), rs.getString(3)))
        }
    }
    println("decrypt calls on the key service: $before before, ${keys.decrypts()} after")
}

// 6. The audit line is committed before the decrypt: if it cannot be written, no value comes back.
// The line can therefore also record an attempt whose decrypt failed.
fun reveal(c: Connection, keys: KeyService, actorId: Long, table: String, column: String, rowId: Long, purpose: String): String {
    check(c.autoCommit) { "reveal needs autocommit: the audit line must be committed before the decrypt" }
    // Only a table and column the inventory marks as encrypted may reach the SQL text.
    val domain = inventory(c).find { it.table == table && it.column == column && it.kind.endsWith("_encrypted") }?.kind
        ?: error("$table.$column is not an encrypted personal column")
    val sealed = c.prepareStatement("SELECT \"$column\" FROM \"$table\" WHERE id = ? AND \"$column\" IS NOT NULL").use { ps ->
        ps.setLong(1, rowId)
        ps.executeQuery().use { rs ->
            if (!rs.next()) error("$table.$column id=$rowId: no value")
            rs.getBytes(1)
        }
    }
    c.prepareStatement(
        "INSERT INTO audit_log (actor_id, action, table_name, column_name, row_id, purpose) VALUES (?, 'reveal', ?, ?, ?, ?)"
    ).use { ps ->
        ps.setLong(1, actorId)
        ps.setString(2, table)
        ps.setString(3, column)
        ps.setLong(4, rowId)
        ps.setString(5, purpose)
        ps.executeUpdate()
    }
    return String(keys.decrypt(domain.removePrefix("personal_").removeSuffix("_encrypted"), sealed))
}

fun printNewestAuditLine(c: Connection) {
    c.createStatement().use { st ->
        st.executeQuery(
            "SELECT id, created_at, actor_id, action, table_name, column_name, row_id, purpose FROM audit_log ORDER BY id DESC LIMIT 1"
        ).use { rs ->
            while (rs.next()) {
                val at = rs.getObject(2, OffsetDateTime::class.java).toInstant().truncatedTo(ChronoUnit.SECONDS)
                println("audit #${rs.getLong(1)} $at actor=${rs.getLong(3)} ${rs.getString(4)} " +
                    "${rs.getString(5)}.${rs.getString(6)} row=${rs.getLong(7)} purpose=${rs.getString(8)}")
            }
        }
    }
}

fun main() {
    val keys = KeyService(env("KEYS_URL", "http://keys:8200"))
    connect().use { c ->
        heading("1. Inventory of personal-data columns (from the catalogue)")
        val inv = inventory(c)
        println("%-16s %-16s %-32s %-11s %s".format("table", "column", "kind (domain)", "subject", "retention"))
        inv.forEach { println("%-16s %-16s %-32s %-11s %s".format(it.table, it.column, it.kind, it.subject, it.retention)) }
        println("${inv.size} personal-data columns")

        heading("2a. What JDBC reports for domain columns")
        jdbcMetadata(c)

        heading("2b. Insert and read back through JDBC")
        roundTrip(c, keys)

        heading("3. Hook driven by the marks: masked logging")
        maskedLogging(c)

        heading("4a. Hook driven by the catalogue: everything we hold about one person")
        personReport(c, "contact_person", 1)

        heading("4b. Hook driven by the catalogue: columns past their retention")
        deletionDue(c)

        heading("5. Masked read")
        maskedRead(c, keys)

        heading("6. Reveal: one clear value, one audit line")
        println("actor 9001, purpose call_customer: ${reveal(c, keys, 9001, "contact_person", "phone_enc", 1, "call_customer")}")
        try {
            reveal(c, keys, 9001, "contact_person", "phone_enc", 1, "just curious")
            println("purpose 'just curious': NOT REFUSED")
        } catch (e: PSQLException) {
            // Server message only: the full exception text also quotes the refused row.
            println("purpose 'just curious' refused, no value returned: ${e.serverErrorMessage?.message}")
        }
        printNewestAuditLine(c)
    }
}
