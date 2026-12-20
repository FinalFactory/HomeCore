package de.homecore.app.data

import androidx.room.ColumnInfo
import androidx.room.Entity
import androidx.room.TypeConverter
import androidx.room.PrimaryKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
@Entity
data class Account(
    @PrimaryKey val id: String,
    @SerialName("email_address") val address: String,
    val color: String = "",
    val enabled: Boolean = true,
    @SerialName("unread_count") val unread: Int = 0,
)

enum class MailFolder(val title: String, val view: String) {
    Inbox("Inbox", "inbox"), Starred("Starred", "starred"), Sent("Sent", "sent"),
    Archive("Archive", "archived"), Trash("Trash", "trash"), All("All mail", "all")
}

data class MailChange(
    val read: Boolean? = null,
    val archived: Boolean? = null,
    val starred: Boolean? = null,
    val deleted: Boolean? = null,
)

@Serializable
data class Attachment(
    val id: String,
    val filename: String = "attachment",
    @SerialName("content_type") val contentType: String = "application/octet-stream",
    @SerialName("size_bytes") val size: Long = 0,
)

class MailConverters {
    @TypeConverter fun strings(value: List<String>) = wire.encodeToString(value)
    @TypeConverter fun parseStrings(value: String) = wire.decodeFromString<List<String>>(value)
    @TypeConverter fun attachments(value: List<Attachment>) = wire.encodeToString(value)
    @TypeConverter fun parseAttachments(value: String) = wire.decodeFromString<List<Attachment>>(value)
}

@Serializable
@Entity
data class MailEntity(
    @PrimaryKey val id: String,
    @SerialName("account_id") val accountId: String,
    @SerialName("account_email") val accountEmail: String,
    @SerialName("from_addr") val sender: String,
    @SerialName("from_name") val name: String = "",
    val subject: String = "",
    val snippet: String = "",
    @SerialName("received_at") val received: String,
    @SerialName("is_read") val read: Boolean = false,
    @SerialName("is_archived") val archived: Boolean = false,
    val folder: String = "INBOX",
    @ColumnInfo(defaultValue = "0") @SerialName("is_starred") val starred: Boolean = false,
    @ColumnInfo(defaultValue = "0") @SerialName("is_deleted") val deleted: Boolean = false,
    @ColumnInfo(defaultValue = "0") @SerialName("possible_prompt_injection") val suspicious: Boolean = false,
    @ColumnInfo(defaultValue = "'[]'") val labels: List<String> = emptyList(),
    @ColumnInfo(defaultValue = "'[]'") @SerialName("to_addrs") val recipients: List<String> = emptyList(),
    @ColumnInfo(defaultValue = "''") @SerialName("account_color") val accountColor: String = "",
    @SerialName("has_attachments") val attachments: Boolean = false,
)

// The list endpoint never returns bodies. Keep them out of list queries and summary upserts.
@Entity
data class MailBody(
    @PrimaryKey val id: String,
    val plain: String,
    val header: String?,
    val extraction: String?,
    val authentication: String? = null,
    val html: String? = null,
    @ColumnInfo(defaultValue = "'[]'") val cc: List<String> = emptyList(),
    @ColumnInfo(defaultValue = "'[]'") val attachments: List<Attachment> = emptyList(),
)

// Enrichment can precede both the list and the detail request.
@Entity
data class Extraction(@PrimaryKey val id: String, val text: String)

@Serializable
data class Approval(
    val id: String,
    @SerialName("module_id") val module: String,
    val title: String,
    val description: String = "",
    val status: String,
    @SerialName("action_type") val actionType: String = "",
    val payload: kotlinx.serialization.json.JsonElement? = null,
)

@Serializable
data class Module(
    @SerialName("module_id") val id: String,
    val label: String,
    val path: String,
    val healthy: Boolean = true,
)
