package de.homecore.app.data

import androidx.room.AutoMigration
import androidx.room.TypeConverters
import androidx.room.Database
import androidx.room.RoomDatabase

@TypeConverters(MailConverters::class)
@Database(entities = [Account::class, MailEntity::class, MailBody::class, Extraction::class], version = 3,
    autoMigrations = [AutoMigration(from = 2, to = 3)], exportSchema = true)
abstract class HomeCoreDatabase : RoomDatabase() {
    abstract fun mail(): MailDao
}
