package poc

import jakarta.persistence.EntityManagerFactory
import org.hibernate.jpa.HibernatePersistenceConfiguration
import kotlin.system.exitProcess

private val failures = mutableListOf<String>()

private fun heading(text: String) = println("\n=== $text ===")

private fun expect(ok: Boolean, what: String) {
    println((if (ok) "PASS  " else "FAIL  ") + what)
    if (!ok) failures += what
}

private fun bootstrap(vararg entities: Class<*>): EntityManagerFactory {
    val config = HibernatePersistenceConfiguration("gdpr-poc")
        .jdbcUrl(System.getenv("JDBC_URL"))
        .jdbcCredentials(System.getenv("DB_USER"), System.getenv("DB_PASSWORD"))
        .property("hibernate.default_schema", "field_service")
        .property("hibernate.hbm2ddl.auto", "validate")
    entities.forEach { config.managedClass(it) }
    return config.createEntityManagerFactory()
}

fun main() {
    heading("a. Start-up validation with the marked entities")
    val emf = try {
        bootstrap(ContactPerson::class.java, WorkOrder::class.java)
    } catch (e: Exception) {
        expect(false, "Hibernate validated ContactPerson and WorkOrder against the database: " + e.message)
        println("\nFAILED: " + failures.joinToString("; "))
        exitProcess(1)
    }
    expect(true, "Hibernate validated ContactPerson and WorkOrder against the database")

    heading("b. The same table mapped without the mark")
    val unmarked = runCatching { bootstrap(ContactPersonUnmarked::class.java).close() }.exceptionOrNull()
    if (unmarked != null) {
        val message = generateSequence(unmarked) { it.cause }.last().message ?: unmarked.toString()
        println("Framework message: $message")
        println("This is the point: the mark is visible in the code, and the application does not start when it is missing.")
    }
    expect(unmarked != null, "validation failed for the entity without columnDefinition")

    heading("b2. The annotation alone, the field stays a String")
    val annotatedFactory = runCatching { bootstrap(ContactPersonAnnotated::class.java) }
    expect(annotatedFactory.isSuccess, "validation passed for a String field with columnDefinition = \"personal_text\"")
    annotatedFactory.getOrNull()?.let { factory ->
        val plainEm = factory.createEntityManager()
        val id = (plainEm.createNativeQuery("select min(id) from field_service.contact_person").singleResult as Number).toLong()
        val plain = plainEm.find(ContactPersonAnnotated::class.java, id)
        println("Read as a plain String: ${plain.fullName}")
        expect(plain.fullName.isNotBlank() && plain.fullName != "***", "a plain String field reads the stored value")
        plainEm.close()
        factory.close()
    }

    heading("c. Inventory from the view personal_data_inventory")
    val em = emf.createEntityManager()
    @Suppress("UNCHECKED_CAST")
    val rows = em.createNativeQuery(
        "select table_name, column_name, kind, subject from field_service.personal_data_inventory order by 1, 2"
    ).resultList as List<Array<Any?>>
    rows.forEach { println("%-16s %-14s %-15s subject=%s".format(*it)) }
    expect(rows.any { it[0] == "contact_person" && it[1] == "full_name" && it[2] == "personal_text" && it[3] == "contact" },
        "contact_person.full_name is listed as personal_text, subject contact")
    expect(rows.any { it[0] == "work_order" && it[1] == "extra" && it[2] == "personal_json" },
        "work_order.extra is listed as personal_json")

    heading("d. Write and read one contact, rolled back")
    val secret = "Test Person"
    val secretEmail = "test.person@example.invalid"
    em.transaction.begin()
    try {
        val contact = ContactPerson(1, PersonalText(secret), PersonalText(secretEmail), PersonalActor("u-9001"))
        em.persist(contact)
        em.flush()
        em.clear()
        val back = em.find(ContactPerson::class.java, contact.id)
        println("Entity printed: $back")
        println("reveal() gives: ${back.fullName.reveal()}")
        expect(back.fullName.toString() == "***" && back.fullName.reveal() == secret, "fullName prints *** and reveal() returns the value")
        expect(back.email?.reveal() == secretEmail, "email survives the round trip")

        heading("e. Printing a whole entity never shows a personal value")
        // The first order whose extra field still holds data: a retention run empties the older ones.
        val workOrderId = (em.createNativeQuery("select min(id) from field_service.work_order where extra::text <> '{}'").singleResult as Number).toLong()
        val workOrder = em.find(WorkOrder::class.java, workOrderId)
        val printed = listOf(
            back.toString(),
            "template: $back",
            "log line: contact saved -> " + back,
            workOrder.toString(),
            "extra alone: ${workOrder.extra}",
        )
        printed.forEach(::println)
        val personalValues = listOf(secret, secretEmail, "noor.planner", "alex.sample", "Jo Testperson")
        expect(printed.none { line -> personalValues.any { it in line } }, "no printed line holds a personal value")
        expect(workOrder.extra.toString() == "***" && workOrder.extra?.reveal()?.let { it.isNotBlank() && it != "{}" } == true,
            "work_order.extra prints *** and reveal() returns the JSON")
    } finally {
        em.transaction.rollback()
    }
    val left = em.createNativeQuery("select count(*) from field_service.contact_person where email = :e")
        .setParameter("e", secretEmail).singleResult as Number
    expect(left.toInt() == 0, "the written contact was rolled back")
    em.close()

    heading("f. An e-mail saved as createdBy")
    val em2 = emf.createEntityManager()
    val ruleThere = (em2.createNativeQuery(
        "select count(*) from pg_constraint c join pg_type t on t.oid = c.contypid where t.typname = 'personal_actor' and c.convalidated"
    ).singleResult as Number).toInt() > 0
    em2.transaction.begin()
    val refused = try {
        em2.persist(ContactPerson(1, PersonalText("Test Person"), null, PersonalActor("someone@example.invalid")))
        em2.flush()
        null
    } catch (e: Exception) {
        generateSequence<Throwable>(e) { it.cause }.last().message
    } finally {
        em2.transaction.rollback()
        em2.close()
    }
    if (ruleThere) {
        println("Database message: $refused")
        expect(refused != null, "the database refused an e-mail as createdBy")
    } else {
        println("The rule is not there yet: run make gap1. The database accepts the e-mail for now (rolled back).")
        expect(refused == null, "before the rule exists the e-mail is accepted")
    }
    emf.close()

    if (failures.isNotEmpty()) {
        println("\nFAILED: " + failures.joinToString("; "))
        exitProcess(1)
    }
    println("\nAll steps behaved as expected.")
}
