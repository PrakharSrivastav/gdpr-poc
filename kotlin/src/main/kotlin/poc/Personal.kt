package poc

import jakarta.persistence.AttributeConverter
import jakarta.persistence.Converter

// The value stays private, so a log line or a string template cannot leak it. The limit: the framework's own SQL parameter logging prints bound values when someone turns it on.
class PersonalText(private val value: String) {
    override fun toString() = "***"
    fun reveal() = value
}

class PersonalActor(private val value: String) {
    override fun toString() = "***"
    fun reveal() = value
}

class PersonalJson(private val value: String) {
    override fun toString() = "***"
    fun reveal() = value
}

@Converter
class PersonalTextConverter : AttributeConverter<PersonalText?, String?> {
    override fun convertToDatabaseColumn(attribute: PersonalText?) = attribute?.reveal()
    override fun convertToEntityAttribute(dbData: String?) = dbData?.let(::PersonalText)
}

@Converter
class PersonalJsonConverter : AttributeConverter<PersonalJson?, String?> {
    override fun convertToDatabaseColumn(attribute: PersonalJson?) = attribute?.reveal()
    override fun convertToEntityAttribute(dbData: String?) = dbData?.let(::PersonalJson)
}

@Converter
class PersonalActorConverter : AttributeConverter<PersonalActor?, String?> {
    override fun convertToDatabaseColumn(attribute: PersonalActor?) = attribute?.reveal()
    override fun convertToEntityAttribute(dbData: String?) = dbData?.let(::PersonalActor)
}
