package de.homecore.app.data

import androidx.room.*
import kotlinx.coroutines.flow.Flow

@Dao
interface MailDao {
    @Query("SELECT * FROM Account ORDER BY address COLLATE NOCASE")
    fun accounts(): Flow<List<Account>>

    @Query("""
        SELECT m.* FROM MailEntity m
        WHERE (:account IS NULL OR accountId = :account)
          AND deleted = (:view = 'trash')
          AND ( :view IN ('all', 'trash')
             OR (:view = 'inbox' AND folder = 'INBOX' AND NOT archived)
             OR (:view = 'starred' AND starred)
             OR (:view = 'sent' AND folder = 'SENT')
             OR (:view = 'archived' AND archived) )
          AND (:term = '' OR m.id IN (:remoteMatches) OR
              instr(lower(subject || ' ' || sender || ' ' || name || ' ' || accountEmail ||
                ' ' || recipients || ' ' || snippet), lower(:term)) > 0 OR EXISTS (
                  SELECT 1 FROM MailBody b WHERE b.id = m.id AND instr(lower(b.plain), lower(:term)) > 0
              ))
        ORDER BY julianday(received) DESC, id DESC
    """)
    fun search(account: String?, view: String, term: String, remoteMatches: List<String>): Flow<List<MailEntity>>

    @Query("SELECT deleted FROM MailEntity WHERE id = :id")
    suspend fun isDeleted(id: String): Boolean?

    @Query("SELECT * FROM MailEntity WHERE id = :id")
    fun message(id: String): Flow<MailEntity?>

    @Query("""SELECT b.id, b.plain, b.header, b.authentication, b.html, b.cc, b.attachments, coalesce(e.text, b.extraction) AS extraction
        FROM MailBody b LEFT JOIN Extraction e ON b.id = e.id WHERE b.id = :id""")
    fun body(id: String): Flow<MailBody?>

    @Upsert suspend fun saveExtraction(extraction: Extraction)
    @Upsert suspend fun upsert(messages: List<MailEntity>)
    @Upsert suspend fun save(body: MailBody)
    @Query("DELETE FROM Extraction WHERE id = :id") suspend fun clearExtraction(id: String)

    @Transaction
    suspend fun saveDetail(message: MailEntity, body: MailBody) {
        upsert(listOf(message))
        if (body.extraction != null) clearExtraction(body.id)
        save(body)
    }
    @Insert suspend fun insertAccounts(accounts: List<Account>)
    @Query("DELETE FROM Account") suspend fun clearAccounts()

    @Query("DELETE FROM MailEntity WHERE accountId NOT IN (SELECT id FROM Account)")
    suspend fun removeOrphans()

    @Query("DELETE FROM MailBody WHERE id NOT IN (SELECT id FROM MailEntity)")
    suspend fun pruneBodies()

    @Query("DELETE FROM Extraction WHERE id IN (SELECT id FROM MailEntity WHERE accountId NOT IN (SELECT id FROM Account))")
    suspend fun removeAccountExtractions()

    @Transaction
    suspend fun replaceAccounts(accounts: List<Account>) {
        clearAccounts()
        insertAccounts(accounts)
        removeAccountExtractions()
        removeOrphans()
        pruneBodies()
    }

    @Query("""UPDATE MailEntity SET read = coalesce(:read, read), archived = coalesce(:archived, archived),
        starred = coalesce(:starred, starred), deleted = coalesce(:deleted, deleted) WHERE id = :id""")
    suspend fun flags(id: String, read: Boolean?, archived: Boolean?, starred: Boolean?, deleted: Boolean?)
}
