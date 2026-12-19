package de.homecore.app.data

import androidx.room.Entity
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
    val spf: String? = null,
    val dkim: String? = null,
    val dmarc: String? = null,
) {
    val verified get() = listOf(spf, dkim, dmarc).all { it.equals("pass", true) }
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
    @SerialName("has_attachments") val attachments: Boolean = false,
)

// The list endpoint never returns bodies. Keep them out of list queries and summary upserts.
@Entity
data class MailBody(
    @PrimaryKey val id: String,
    val plain: String,
    val header: String?,
    val extraction: String?,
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
)

@Serializable
data class Module(
    @SerialName("module_id") val id: String,
    val label: String,
    val path: String,
    val healthy: Boolean = true,
)
