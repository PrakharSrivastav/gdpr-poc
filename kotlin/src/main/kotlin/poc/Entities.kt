package poc

import jakarta.persistence.Column
import jakarta.persistence.Convert
import jakarta.persistence.Entity
import jakarta.persistence.GeneratedValue
import jakarta.persistence.GenerationType
import jakarta.persistence.Id
import jakarta.persistence.Table
import org.hibernate.annotations.JdbcTypeCode
import org.hibernate.type.SqlTypes

// The columnDefinition names the marking type. With validation on, the application does not start without it.
@Entity
@Table(name = "contact_person")
class ContactPerson(
    @Column(name = "tenant_id") var tenantId: Long,
    @Convert(converter = PersonalTextConverter::class)
    @Column(name = "full_name", columnDefinition = "personal_text") var fullName: PersonalText,
    @Convert(converter = PersonalTextConverter::class)
    @Column(columnDefinition = "personal_text") var email: PersonalText?,
    @Convert(converter = PersonalActorConverter::class)
    @Column(name = "created_by", columnDefinition = "personal_actor") var createdBy: PersonalActor,
) {
    @Id @GeneratedValue(strategy = GenerationType.IDENTITY) var id: Long? = null

    override fun toString() = "ContactPerson(id=$id, tenantId=$tenantId, fullName=$fullName, email=$email, createdBy=$createdBy)"
}

@Entity
@Table(name = "work_order")
class WorkOrder(
    var title: String,
    @Convert(converter = PersonalTextConverter::class)
    @Column(name = "performed_by", columnDefinition = "personal_text") var performedBy: PersonalText?,
    @Convert(converter = PersonalJsonConverter::class)
    @JdbcTypeCode(SqlTypes.JSON)
    @Column(columnDefinition = "personal_json") var extra: PersonalJson?,
) {
    @Id @GeneratedValue(strategy = GenerationType.IDENTITY) var id: Long? = null

    override fun toString() = "WorkOrder(id=$id, title=$title, performedBy=$performedBy, extra=$extra)"
}

// Same table, the annotation alone: the field stays a String, with no wrapper type and no converter.
@Entity(name = "ContactPersonAnnotated")
@Table(name = "contact_person")
class ContactPersonAnnotated(@Column(name = "full_name", columnDefinition = "personal_text") var fullName: String) {
    @Id @GeneratedValue(strategy = GenerationType.IDENTITY) var id: Long? = null
}

// Same table as ContactPerson, but full_name has no columnDefinition: validation must fail.
@Entity(name = "ContactPersonUnmarked")
@Table(name = "contact_person")
class ContactPersonUnmarked(@Column(name = "full_name") var fullName: String) {
    @Id @GeneratedValue(strategy = GenerationType.IDENTITY) var id: Long? = null
}
