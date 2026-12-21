# Keep runtime metadata used by kotlinx.serialization and OkHttp's public suffix resource.
-keepattributes Signature,InnerClasses,EnclosingMethod,RuntimeVisibleAnnotations,AnnotationDefault
-keepnames class okhttp3.internal.publicsuffix.PublicSuffixDatabase
-keepclassmembers,allowoptimization class de.homecore.app.data.** {
    public static ** Companion;
    public static ** INSTANCE;
}
-keepclassmembers,allowoptimization class de.homecore.app.data.**$Companion {
    kotlinx.serialization.KSerializer serializer(...);
}

# Room locates the generated database implementation by name.
-keepnames class de.homecore.app.data.HomeCoreDatabase
-keep class de.homecore.app.data.HomeCoreDatabase_Impl { *; }
-keep class de.homecore.app.data.HomeCoreDatabase_AutoMigration_* { *; }

# Keep Tink and AndroidX Security Crypto classes intact for EncryptedSharedPreferences.
-keep class androidx.security.crypto.** { *; }
-keep class com.google.crypto.tink.proto.** { *; }
-keep class com.google.crypto.tink.integration.android.** { *; }
-keep class com.google.crypto.tink.aead.** { *; }
-keep class com.google.crypto.tink.daead.** { *; }

# Tink references these compile-time Error Prone annotations only.
-dontwarn com.google.errorprone.annotations.CanIgnoreReturnValue
-dontwarn com.google.errorprone.annotations.CheckReturnValue
-dontwarn com.google.errorprone.annotations.Immutable
-dontwarn com.google.errorprone.annotations.InlineMe
-dontwarn com.google.errorprone.annotations.RestrictedApi
