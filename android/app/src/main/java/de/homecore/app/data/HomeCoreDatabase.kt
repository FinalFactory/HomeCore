package de.homecore.app.data

import androidx.room.Database
import androidx.room.RoomDatabase

@Database(entities = [Account::class, MailEntity::class, MailBody::class, Extraction::class], version = 1, exportSchema = false)
abstract class HomeCoreDatabase : RoomDatabase() {
    abstract fun mail(): MailDao
}
