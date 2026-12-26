package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Migration tek bir şema sürümü. Her sürüm bir kez uygulanır ve
// kokpit_schema_migrations tablosuna kaydedilir. Uygulanmış bir migration asla
// değiştirilmez; değişiklik yeni bir sürümle yapılır.
type Migration struct {
	Version  int
	Name     string
	MySQL    []string // MySQL / MariaDB ifadeleri (her biri tek ifade)
	Postgres []string // PostgreSQL ifadeleri
	// Data Go ile yapılan veri taşıması (ifadeler yoksa veya ifadelerden sonra).
	// Kullanıcı dizini (kullanıcı adı → kimlik) gerektirir; dizin yoksa migration
	// çalışmaz. DDL içermeyen bu migration'lar her iki motorda da tek işlemdedir.
	Data func(ctx context.Context, tx *sql.Tx, pg bool, users map[string]string) error
}

const migrationsTable = "kokpit_schema_migrations"

// mysqlTableOpts MySQL ve MariaDB'de ortak tablo seçenekleri (Türkçe karakterler için utf8mb4).
const mysqlTableOpts = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci"

// migrations sürüm sırasıyla tüm migration'lar. Yeni sürümler sona eklenir.
// MySQL'de DDL işlem (transaction) içinde geri alınamadığı için ifadeler
// tekrar çalıştırılabilir yazılır (IF NOT EXISTS, indeksler CREATE TABLE içinde).
var migrations = []Migration{
	{
		Version: 1,
		Name:    "bildirimler",
		MySQL: []string{
			`CREATE TABLE IF NOT EXISTS kokpit_notifications (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	username VARCHAR(64) NOT NULL,
	kind VARCHAR(32) NULL,
	title VARCHAR(200) NOT NULL,
	body TEXT NULL,
	link VARCHAR(300) NULL,
	created_at BIGINT NOT NULL,
	read_at BIGINT NULL,
	INDEX kokpit_notifications_user_created (username, created_at)
)` + mysqlTableOpts,
		},
		Postgres: []string{
			`CREATE TABLE IF NOT EXISTS kokpit_notifications (
	id BIGSERIAL PRIMARY KEY,
	username VARCHAR(64) NOT NULL,
	kind VARCHAR(32) NULL,
	title VARCHAR(200) NOT NULL,
	body TEXT NULL,
	link VARCHAR(300) NULL,
	created_at BIGINT NOT NULL,
	read_at BIGINT NULL
)`,
			`CREATE INDEX IF NOT EXISTS kokpit_notifications_user_created ON kokpit_notifications (username, created_at)`,
		},
	},
	{
		Version:  2,
		Name:     "notlar ve ekler",
		MySQL:    notesMySQL,
		Postgres: notesPostgres,
	},
	{
		Version:  3,
		Name:     "görevler",
		MySQL:    tasksMySQL,
		Postgres: tasksPostgres,
	},
	{
		Version:  4,
		Name:     "dosyalar, galeri ve medya",
		MySQL:    filesMySQL,
		Postgres: filesPostgres,
	},
	{
		Version:  5,
		Name:     "sohbet",
		MySQL:    chatMySQL,
		Postgres: chatPostgres,
	},
	{
		Version: 6,
		Name:    "kullanıcı kimlikleri",
		Data:    migrateUserIDs,
	},
	{
		Version:  7,
		Name:     "Yankı (internetsiz sohbet)",
		MySQL:    yankiMySQL,
		Postgres: yankiPostgres,
	},
}

// mysqlUser kullanıcı adı ve etiket gibi tam eşleşmesi gereken metin sütunları
// için ikili karşılaştırma (PostgreSQL'deki gibi büyük/küçük harf ve aksan duyarlı).
const mysqlBin = " CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"

// Migration 2: notlar, klasörler, etiketler, paylaşımlar ve ekler.
var notesMySQL = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_note_folders (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	name VARCHAR(100) NOT NULL,
	parent_id BIGINT NULL,
	created_at BIGINT NOT NULL,
	INDEX kokpit_note_folders_owner (owner),
	INDEX kokpit_note_folders_parent (parent_id),
	CONSTRAINT kokpit_note_folders_parent_fk FOREIGN KEY (parent_id) REFERENCES kokpit_note_folders (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_notes (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	folder_id BIGINT NULL,
	title VARCHAR(200) NOT NULL,
	body MEDIUMTEXT NOT NULL,
	pinned BOOLEAN NOT NULL DEFAULT FALSE,
	archived BOOLEAN NOT NULL DEFAULT FALSE,
	version INT NOT NULL DEFAULT 1,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	updated_by VARCHAR(64)` + mysqlBin + ` NULL,
	INDEX kokpit_notes_owner_updated (owner, updated_at),
	INDEX kokpit_notes_folder (folder_id),
	CONSTRAINT kokpit_notes_folder_fk FOREIGN KEY (folder_id) REFERENCES kokpit_note_folders (id) ON DELETE SET NULL
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_note_tags (
	note_id BIGINT NOT NULL,
	tag VARCHAR(40)` + mysqlBin + ` NOT NULL,
	PRIMARY KEY (note_id, tag),
	INDEX kokpit_note_tags_tag (tag),
	CONSTRAINT kokpit_note_tags_note_fk FOREIGN KEY (note_id) REFERENCES kokpit_notes (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_note_shares (
	note_id BIGINT NOT NULL,
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	can_edit BOOLEAN NOT NULL,
	PRIMARY KEY (note_id, username),
	INDEX kokpit_note_shares_username (username),
	CONSTRAINT kokpit_note_shares_note_fk FOREIGN KEY (note_id) REFERENCES kokpit_notes (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_attachments (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	kind VARCHAR(10) NOT NULL,
	ref_id BIGINT NOT NULL,
	filename VARCHAR(255) NOT NULL,
	mime VARCHAR(100) NOT NULL,
	size BIGINT NOT NULL,
	stored VARCHAR(80) NOT NULL,
	created_at BIGINT NOT NULL,
	INDEX kokpit_attachments_ref (kind, ref_id)
)` + mysqlTableOpts,
}

var notesPostgres = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_note_folders (
	id BIGSERIAL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	name VARCHAR(100) NOT NULL,
	parent_id BIGINT NULL REFERENCES kokpit_note_folders (id) ON DELETE CASCADE,
	created_at BIGINT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_note_folders_owner ON kokpit_note_folders (owner)`,
	`CREATE INDEX IF NOT EXISTS kokpit_note_folders_parent ON kokpit_note_folders (parent_id)`,
	`CREATE TABLE IF NOT EXISTS kokpit_notes (
	id BIGSERIAL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	folder_id BIGINT NULL REFERENCES kokpit_note_folders (id) ON DELETE SET NULL,
	title VARCHAR(200) NOT NULL,
	body TEXT NOT NULL,
	pinned BOOLEAN NOT NULL DEFAULT FALSE,
	archived BOOLEAN NOT NULL DEFAULT FALSE,
	version INT NOT NULL DEFAULT 1,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	updated_by VARCHAR(64) NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_notes_owner_updated ON kokpit_notes (owner, updated_at)`,
	`CREATE INDEX IF NOT EXISTS kokpit_notes_folder ON kokpit_notes (folder_id)`,
	`CREATE TABLE IF NOT EXISTS kokpit_note_tags (
	note_id BIGINT NOT NULL REFERENCES kokpit_notes (id) ON DELETE CASCADE,
	tag VARCHAR(40) NOT NULL,
	PRIMARY KEY (note_id, tag)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_note_tags_tag ON kokpit_note_tags (tag)`,
	`CREATE TABLE IF NOT EXISTS kokpit_note_shares (
	note_id BIGINT NOT NULL REFERENCES kokpit_notes (id) ON DELETE CASCADE,
	username VARCHAR(64) NOT NULL,
	can_edit BOOLEAN NOT NULL,
	PRIMARY KEY (note_id, username)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_note_shares_username ON kokpit_note_shares (username)`,
	`CREATE TABLE IF NOT EXISTS kokpit_attachments (
	id BIGSERIAL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	kind VARCHAR(10) NOT NULL,
	ref_id BIGINT NOT NULL,
	filename VARCHAR(255) NOT NULL,
	mime VARCHAR(100) NOT NULL,
	size BIGINT NOT NULL,
	stored VARCHAR(80) NOT NULL,
	created_at BIGINT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_attachments_ref ON kokpit_attachments (kind, ref_id)`,
}

// Migration 3: projeler, sütunlar, görevler ve ayrıntıları. kokpit_tasks.column_id
// sütun silinince kendiliğinden silinmez (görevler kodda başka sütuna taşınır).
var tasksMySQL = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_projects (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	name VARCHAR(100) NOT NULL,
	description TEXT NULL,
	color VARCHAR(16) NULL,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	archived BOOLEAN NOT NULL DEFAULT FALSE,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	INDEX kokpit_projects_owner (owner)
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_project_members (
	project_id BIGINT NOT NULL,
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	role VARCHAR(10) NOT NULL,
	PRIMARY KEY (project_id, username),
	INDEX kokpit_project_members_username (username),
	CONSTRAINT kokpit_project_members_project_fk FOREIGN KEY (project_id) REFERENCES kokpit_projects (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_task_columns (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	project_id BIGINT NOT NULL,
	name VARCHAR(60) NOT NULL,
	position INT NOT NULL,
	is_done BOOLEAN NOT NULL DEFAULT FALSE,
	INDEX kokpit_task_columns_project (project_id, position),
	CONSTRAINT kokpit_task_columns_project_fk FOREIGN KEY (project_id) REFERENCES kokpit_projects (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_tasks (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	project_id BIGINT NOT NULL,
	column_id BIGINT NOT NULL,
	title VARCHAR(200) NOT NULL,
	description TEXT NULL,
	priority SMALLINT NOT NULL DEFAULT 0,
	due_at BIGINT NULL,
	position DOUBLE PRECISION NOT NULL,
	created_by VARCHAR(64)` + mysqlBin + ` NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	completed_at BIGINT NULL,
	due_notified_at BIGINT NULL,
	version INT NOT NULL DEFAULT 1,
	INDEX kokpit_tasks_project_column_position (project_id, column_id, position),
	INDEX kokpit_tasks_column (column_id),
	INDEX kokpit_tasks_due (due_at),
	CONSTRAINT kokpit_tasks_project_fk FOREIGN KEY (project_id) REFERENCES kokpit_projects (id) ON DELETE CASCADE,
	CONSTRAINT kokpit_tasks_column_fk FOREIGN KEY (column_id) REFERENCES kokpit_task_columns (id)
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_task_assignees (
	task_id BIGINT NOT NULL,
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	PRIMARY KEY (task_id, username),
	INDEX kokpit_task_assignees_username (username),
	CONSTRAINT kokpit_task_assignees_task_fk FOREIGN KEY (task_id) REFERENCES kokpit_tasks (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_task_labels (
	task_id BIGINT NOT NULL,
	label VARCHAR(40)` + mysqlBin + ` NOT NULL,
	PRIMARY KEY (task_id, label),
	CONSTRAINT kokpit_task_labels_task_fk FOREIGN KEY (task_id) REFERENCES kokpit_tasks (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_task_checklist (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	task_id BIGINT NOT NULL,
	text VARCHAR(300) NOT NULL,
	done BOOLEAN NOT NULL DEFAULT FALSE,
	position INT NOT NULL,
	INDEX kokpit_task_checklist_task (task_id, position),
	CONSTRAINT kokpit_task_checklist_task_fk FOREIGN KEY (task_id) REFERENCES kokpit_tasks (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_task_comments (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	task_id BIGINT NOT NULL,
	author VARCHAR(64)` + mysqlBin + ` NOT NULL,
	body TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	edited_at BIGINT NULL,
	INDEX kokpit_task_comments_task (task_id, created_at),
	CONSTRAINT kokpit_task_comments_task_fk FOREIGN KEY (task_id) REFERENCES kokpit_tasks (id) ON DELETE CASCADE
)` + mysqlTableOpts,
}

var tasksPostgres = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_projects (
	id BIGSERIAL PRIMARY KEY,
	name VARCHAR(100) NOT NULL,
	description TEXT NULL,
	color VARCHAR(16) NULL,
	owner VARCHAR(64) NOT NULL,
	archived BOOLEAN NOT NULL DEFAULT FALSE,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_projects_owner ON kokpit_projects (owner)`,
	`CREATE TABLE IF NOT EXISTS kokpit_project_members (
	project_id BIGINT NOT NULL REFERENCES kokpit_projects (id) ON DELETE CASCADE,
	username VARCHAR(64) NOT NULL,
	role VARCHAR(10) NOT NULL,
	PRIMARY KEY (project_id, username)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_project_members_username ON kokpit_project_members (username)`,
	`CREATE TABLE IF NOT EXISTS kokpit_task_columns (
	id BIGSERIAL PRIMARY KEY,
	project_id BIGINT NOT NULL REFERENCES kokpit_projects (id) ON DELETE CASCADE,
	name VARCHAR(60) NOT NULL,
	position INT NOT NULL,
	is_done BOOLEAN NOT NULL DEFAULT FALSE
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_task_columns_project ON kokpit_task_columns (project_id, position)`,
	`CREATE TABLE IF NOT EXISTS kokpit_tasks (
	id BIGSERIAL PRIMARY KEY,
	project_id BIGINT NOT NULL REFERENCES kokpit_projects (id) ON DELETE CASCADE,
	column_id BIGINT NOT NULL REFERENCES kokpit_task_columns (id),
	title VARCHAR(200) NOT NULL,
	description TEXT NULL,
	priority SMALLINT NOT NULL DEFAULT 0,
	due_at BIGINT NULL,
	position DOUBLE PRECISION NOT NULL,
	created_by VARCHAR(64) NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	completed_at BIGINT NULL,
	due_notified_at BIGINT NULL,
	version INT NOT NULL DEFAULT 1
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_tasks_project_column_position ON kokpit_tasks (project_id, column_id, position)`,
	`CREATE INDEX IF NOT EXISTS kokpit_tasks_column ON kokpit_tasks (column_id)`,
	`CREATE INDEX IF NOT EXISTS kokpit_tasks_due ON kokpit_tasks (due_at)`,
	`CREATE TABLE IF NOT EXISTS kokpit_task_assignees (
	task_id BIGINT NOT NULL REFERENCES kokpit_tasks (id) ON DELETE CASCADE,
	username VARCHAR(64) NOT NULL,
	PRIMARY KEY (task_id, username)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_task_assignees_username ON kokpit_task_assignees (username)`,
	`CREATE TABLE IF NOT EXISTS kokpit_task_labels (
	task_id BIGINT NOT NULL REFERENCES kokpit_tasks (id) ON DELETE CASCADE,
	label VARCHAR(40) NOT NULL,
	PRIMARY KEY (task_id, label)
)`,
	`CREATE TABLE IF NOT EXISTS kokpit_task_checklist (
	id BIGSERIAL PRIMARY KEY,
	task_id BIGINT NOT NULL REFERENCES kokpit_tasks (id) ON DELETE CASCADE,
	text VARCHAR(300) NOT NULL,
	done BOOLEAN NOT NULL DEFAULT FALSE,
	position INT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_task_checklist_task ON kokpit_task_checklist (task_id, position)`,
	`CREATE TABLE IF NOT EXISTS kokpit_task_comments (
	id BIGSERIAL PRIMARY KEY,
	task_id BIGINT NOT NULL REFERENCES kokpit_tasks (id) ON DELETE CASCADE,
	author VARCHAR(64) NOT NULL,
	body TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	edited_at BIGINT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_task_comments_task ON kokpit_task_comments (task_id, created_at)`,
}

// Migration 4: kişisel dosyalar (ağaç sadece veritabanında; içerik diskte blob),
// paylaşımlar, parça parça yüklemeler, albümler, medya ilerlemesi ve çalma listeleri.
// "blob" MySQL'de ayrılmış kelime olduğu için orada `blob` olarak yazılır.
// kokpit_files.parent_id ON DELETE CASCADE'e rağmen kalıcı silme kodda en derinden
// başlayarak yapılır (MySQL'de zincirleme silme 15 seviyeyle sınırlı).
var filesMySQL = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_files (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	parent_id BIGINT NULL,
	name VARCHAR(255)` + mysqlBin + ` NOT NULL,
	is_dir BOOLEAN NOT NULL,
	size BIGINT NOT NULL DEFAULT 0,
	mime VARCHAR(100) NOT NULL DEFAULT '',
	` + "`blob`" + ` VARCHAR(80) NULL,
	sha256 CHAR(64) NULL,
	version INT NOT NULL DEFAULT 1,
	kind VARCHAR(10) NOT NULL DEFAULT 'other',
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	deleted_at BIGINT NULL,
	trashed BOOLEAN NOT NULL DEFAULT FALSE,
	taken_at BIGINT NULL,
	width INT NULL,
	height INT NULL,
	duration DOUBLE PRECISION NULL,
	gps_lat DOUBLE PRECISION NULL,
	gps_lon DOUBLE PRECISION NULL,
	thumb VARCHAR(80) NULL,
	processed BOOLEAN NOT NULL DEFAULT FALSE,
	INDEX kokpit_files_owner_parent (owner, parent_id),
	INDEX kokpit_files_owner_kind_taken (owner, kind, taken_at),
	INDEX kokpit_files_deleted (deleted_at),
	INDEX kokpit_files_parent (parent_id),
	CONSTRAINT kokpit_files_parent_fk FOREIGN KEY (parent_id) REFERENCES kokpit_files (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_file_shares (
	file_id BIGINT NOT NULL,
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	can_edit BOOLEAN NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (file_id, username),
	INDEX kokpit_file_shares_username (username),
	CONSTRAINT kokpit_file_shares_file_fk FOREIGN KEY (file_id) REFERENCES kokpit_files (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_uploads (
	id VARCHAR(40) NOT NULL PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	parent_id BIGINT NULL,
	name VARCHAR(255)` + mysqlBin + ` NOT NULL,
	size BIGINT NOT NULL,
	received BIGINT NOT NULL DEFAULT 0,
	` + "`blob`" + ` VARCHAR(80) NOT NULL,
	created_at BIGINT NOT NULL,
	expires_at BIGINT NOT NULL,
	INDEX kokpit_uploads_owner (owner)
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_albums (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	name VARCHAR(100)` + mysqlBin + ` NOT NULL,
	cover_file_id BIGINT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	INDEX kokpit_albums_owner (owner)
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_album_items (
	album_id BIGINT NOT NULL,
	file_id BIGINT NOT NULL,
	added_at BIGINT NOT NULL,
	PRIMARY KEY (album_id, file_id),
	INDEX kokpit_album_items_file (file_id),
	CONSTRAINT kokpit_album_items_album_fk FOREIGN KEY (album_id) REFERENCES kokpit_albums (id) ON DELETE CASCADE,
	CONSTRAINT kokpit_album_items_file_fk FOREIGN KEY (file_id) REFERENCES kokpit_files (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_album_shares (
	album_id BIGINT NOT NULL,
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (album_id, username),
	INDEX kokpit_album_shares_username (username),
	CONSTRAINT kokpit_album_shares_album_fk FOREIGN KEY (album_id) REFERENCES kokpit_albums (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_media_progress (
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	file_id BIGINT NOT NULL,
	position DOUBLE PRECISION NOT NULL DEFAULT 0,
	duration DOUBLE PRECISION NOT NULL DEFAULT 0,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (username, file_id),
	INDEX kokpit_media_progress_file (file_id),
	CONSTRAINT kokpit_media_progress_file_fk FOREIGN KEY (file_id) REFERENCES kokpit_files (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_playlists (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	owner VARCHAR(64)` + mysqlBin + ` NOT NULL,
	name VARCHAR(100)` + mysqlBin + ` NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	INDEX kokpit_playlists_owner (owner)
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_playlist_items (
	playlist_id BIGINT NOT NULL,
	file_id BIGINT NOT NULL,
	position INT NOT NULL,
	PRIMARY KEY (playlist_id, file_id),
	INDEX kokpit_playlist_items_file (file_id),
	CONSTRAINT kokpit_playlist_items_playlist_fk FOREIGN KEY (playlist_id) REFERENCES kokpit_playlists (id) ON DELETE CASCADE,
	CONSTRAINT kokpit_playlist_items_file_fk FOREIGN KEY (file_id) REFERENCES kokpit_files (id) ON DELETE CASCADE
)` + mysqlTableOpts,
}

var filesPostgres = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_files (
	id BIGSERIAL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	parent_id BIGINT NULL REFERENCES kokpit_files (id) ON DELETE CASCADE,
	name VARCHAR(255) NOT NULL,
	is_dir BOOLEAN NOT NULL,
	size BIGINT NOT NULL DEFAULT 0,
	mime VARCHAR(100) NOT NULL DEFAULT '',
	blob VARCHAR(80) NULL,
	sha256 CHAR(64) NULL,
	version INT NOT NULL DEFAULT 1,
	kind VARCHAR(10) NOT NULL DEFAULT 'other',
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	deleted_at BIGINT NULL,
	trashed BOOLEAN NOT NULL DEFAULT FALSE,
	taken_at BIGINT NULL,
	width INT NULL,
	height INT NULL,
	duration DOUBLE PRECISION NULL,
	gps_lat DOUBLE PRECISION NULL,
	gps_lon DOUBLE PRECISION NULL,
	thumb VARCHAR(80) NULL,
	processed BOOLEAN NOT NULL DEFAULT FALSE
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_files_owner_parent ON kokpit_files (owner, parent_id)`,
	`CREATE INDEX IF NOT EXISTS kokpit_files_owner_kind_taken ON kokpit_files (owner, kind, taken_at)`,
	`CREATE INDEX IF NOT EXISTS kokpit_files_deleted ON kokpit_files (deleted_at)`,
	`CREATE INDEX IF NOT EXISTS kokpit_files_parent ON kokpit_files (parent_id)`,
	`CREATE TABLE IF NOT EXISTS kokpit_file_shares (
	file_id BIGINT NOT NULL REFERENCES kokpit_files (id) ON DELETE CASCADE,
	username VARCHAR(64) NOT NULL,
	can_edit BOOLEAN NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (file_id, username)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_file_shares_username ON kokpit_file_shares (username)`,
	`CREATE TABLE IF NOT EXISTS kokpit_uploads (
	id VARCHAR(40) NOT NULL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	parent_id BIGINT NULL,
	name VARCHAR(255) NOT NULL,
	size BIGINT NOT NULL,
	received BIGINT NOT NULL DEFAULT 0,
	blob VARCHAR(80) NOT NULL,
	created_at BIGINT NOT NULL,
	expires_at BIGINT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_uploads_owner ON kokpit_uploads (owner)`,
	`CREATE TABLE IF NOT EXISTS kokpit_albums (
	id BIGSERIAL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	name VARCHAR(100) NOT NULL,
	cover_file_id BIGINT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_albums_owner ON kokpit_albums (owner)`,
	`CREATE TABLE IF NOT EXISTS kokpit_album_items (
	album_id BIGINT NOT NULL REFERENCES kokpit_albums (id) ON DELETE CASCADE,
	file_id BIGINT NOT NULL REFERENCES kokpit_files (id) ON DELETE CASCADE,
	added_at BIGINT NOT NULL,
	PRIMARY KEY (album_id, file_id)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_album_items_file ON kokpit_album_items (file_id)`,
	`CREATE TABLE IF NOT EXISTS kokpit_album_shares (
	album_id BIGINT NOT NULL REFERENCES kokpit_albums (id) ON DELETE CASCADE,
	username VARCHAR(64) NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (album_id, username)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_album_shares_username ON kokpit_album_shares (username)`,
	`CREATE TABLE IF NOT EXISTS kokpit_media_progress (
	username VARCHAR(64) NOT NULL,
	file_id BIGINT NOT NULL REFERENCES kokpit_files (id) ON DELETE CASCADE,
	position DOUBLE PRECISION NOT NULL DEFAULT 0,
	duration DOUBLE PRECISION NOT NULL DEFAULT 0,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (username, file_id)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_media_progress_file ON kokpit_media_progress (file_id)`,
	`CREATE TABLE IF NOT EXISTS kokpit_playlists (
	id BIGSERIAL PRIMARY KEY,
	owner VARCHAR(64) NOT NULL,
	name VARCHAR(100) NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_playlists_owner ON kokpit_playlists (owner)`,
	`CREATE TABLE IF NOT EXISTS kokpit_playlist_items (
	playlist_id BIGINT NOT NULL REFERENCES kokpit_playlists (id) ON DELETE CASCADE,
	file_id BIGINT NOT NULL REFERENCES kokpit_files (id) ON DELETE CASCADE,
	position INT NOT NULL,
	PRIMARY KEY (playlist_id, file_id)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_playlist_items_file ON kokpit_playlist_items (file_id)`,
}

// Migration 5: sohbetler (birebir ve grup), üyelikler (okundu işareti, sessiz,
// gizli) ve mesajlar. direct_key birebir sohbetlerde "<a>|<b>" (sıralı kullanıcı
// adları) ve benzersizdir; gruplarda NULL. Mesaj ekleri kokpit_attachments'ta
// (kind = 'chat', ref_id = mesaj). kokpit_chat_messages_created boş mesaj
// temizliği içindir.
var chatMySQL = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_chats (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	kind VARCHAR(10) NOT NULL,
	name VARCHAR(100) NULL,
	direct_key VARCHAR(140)` + mysqlBin + ` NULL,
	created_by VARCHAR(64)` + mysqlBin + ` NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	last_message_id BIGINT NULL,
	last_message_at BIGINT NULL,
	UNIQUE KEY kokpit_chats_direct_key (direct_key),
	INDEX kokpit_chats_last_message_at (last_message_at)
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_chat_members (
	chat_id BIGINT NOT NULL,
	username VARCHAR(64)` + mysqlBin + ` NOT NULL,
	role VARCHAR(10) NOT NULL,
	joined_at BIGINT NOT NULL,
	last_read_id BIGINT NOT NULL DEFAULT 0,
	muted BOOLEAN NOT NULL DEFAULT FALSE,
	hidden BOOLEAN NOT NULL DEFAULT FALSE,
	PRIMARY KEY (chat_id, username),
	INDEX kokpit_chat_members_username (username),
	CONSTRAINT kokpit_chat_members_chat_fk FOREIGN KEY (chat_id) REFERENCES kokpit_chats (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_chat_messages (
	id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	chat_id BIGINT NOT NULL,
	author VARCHAR(64)` + mysqlBin + ` NOT NULL,
	kind VARCHAR(10) NOT NULL DEFAULT 'text',
	body TEXT NOT NULL,
	reply_to BIGINT NULL,
	created_at BIGINT NOT NULL,
	edited_at BIGINT NULL,
	deleted_at BIGINT NULL,
	INDEX kokpit_chat_messages_chat_id (chat_id, id),
	INDEX kokpit_chat_messages_created (created_at),
	CONSTRAINT kokpit_chat_messages_chat_fk FOREIGN KEY (chat_id) REFERENCES kokpit_chats (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	// bildirimlerin kullanıcı adı da ikili karşılaştırılır ("Ali" başkasının, "ali"nin
	// bildirimlerini görmesin; migration 1'de unutulmuştu). Tekrar çalıştırılabilir.
	`ALTER TABLE kokpit_notifications MODIFY username VARCHAR(64)` + mysqlBin + ` NOT NULL`,
}

var chatPostgres = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_chats (
	id BIGSERIAL PRIMARY KEY,
	kind VARCHAR(10) NOT NULL,
	name VARCHAR(100) NULL,
	direct_key VARCHAR(140) NULL,
	created_by VARCHAR(64) NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	last_message_id BIGINT NULL,
	last_message_at BIGINT NULL,
	CONSTRAINT kokpit_chats_direct_key UNIQUE (direct_key)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_chats_last_message_at ON kokpit_chats (last_message_at)`,
	`CREATE TABLE IF NOT EXISTS kokpit_chat_members (
	chat_id BIGINT NOT NULL REFERENCES kokpit_chats (id) ON DELETE CASCADE,
	username VARCHAR(64) NOT NULL,
	role VARCHAR(10) NOT NULL,
	joined_at BIGINT NOT NULL,
	last_read_id BIGINT NOT NULL DEFAULT 0,
	muted BOOLEAN NOT NULL DEFAULT FALSE,
	hidden BOOLEAN NOT NULL DEFAULT FALSE,
	PRIMARY KEY (chat_id, username)
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_chat_members_username ON kokpit_chat_members (username)`,
	`CREATE TABLE IF NOT EXISTS kokpit_chat_messages (
	id BIGSERIAL PRIMARY KEY,
	chat_id BIGINT NOT NULL REFERENCES kokpit_chats (id) ON DELETE CASCADE,
	author VARCHAR(64) NOT NULL,
	kind VARCHAR(10) NOT NULL DEFAULT 'text',
	body TEXT NOT NULL,
	reply_to BIGINT NULL,
	created_at BIGINT NOT NULL,
	edited_at BIGINT NULL,
	deleted_at BIGINT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_chat_messages_chat_id ON kokpit_chat_messages (chat_id, id)`,
	`CREATE INDEX IF NOT EXISTS kokpit_chat_messages_created ON kokpit_chat_messages (created_at)`,
}

// Migration 7: telefondan internetsiz yazılıp sonradan gelen mesajların paket kimliği
// (aynı mesaj iki kez kaydedilmesin) ve yazılma zamanı; sohbetlerin Yankı anahtarları.
// members, anahtarı almış üyelerdir: biri ayrılınca yeni anahtar üretilir.
var yankiMySQL = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_chat_yanki (
	message_id BIGINT NOT NULL PRIMARY KEY,
	client_id CHAR(32)` + mysqlBin + ` NOT NULL,
	sent_at BIGINT NOT NULL,
	UNIQUE KEY kokpit_chat_yanki_client (client_id),
	CONSTRAINT kokpit_chat_yanki_fk FOREIGN KEY (message_id) REFERENCES kokpit_chat_messages (id) ON DELETE CASCADE
)` + mysqlTableOpts,
	`CREATE TABLE IF NOT EXISTS kokpit_chat_keys (
	group_id CHAR(32)` + mysqlBin + ` NOT NULL PRIMARY KEY,
	chat_id BIGINT NOT NULL,
	secret CHAR(64)` + mysqlBin + ` NOT NULL,
	members TEXT NOT NULL,
	replaced_at BIGINT NULL,
	INDEX kokpit_chat_keys_chat (chat_id),
	CONSTRAINT kokpit_chat_keys_fk FOREIGN KEY (chat_id) REFERENCES kokpit_chats (id) ON DELETE CASCADE
)` + mysqlTableOpts,
}

var yankiPostgres = []string{
	`CREATE TABLE IF NOT EXISTS kokpit_chat_yanki (
	message_id BIGINT NOT NULL PRIMARY KEY REFERENCES kokpit_chat_messages (id) ON DELETE CASCADE,
	client_id VARCHAR(32) NOT NULL UNIQUE,
	sent_at BIGINT NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS kokpit_chat_keys (
	group_id VARCHAR(32) NOT NULL PRIMARY KEY,
	chat_id BIGINT NOT NULL REFERENCES kokpit_chats (id) ON DELETE CASCADE,
	secret VARCHAR(64) NOT NULL,
	members TEXT NOT NULL,
	replaced_at BIGINT NULL
)`,
	`CREATE INDEX IF NOT EXISTS kokpit_chat_keys_chat ON kokpit_chat_keys (chat_id)`,
}

// Latest kodda tanımlı en yüksek migration sürümü.
func Latest() int { return latestOf(migrations) }

func latestOf(list []Migration) int {
	if len(list) == 0 {
		return 0
	}
	return list[len(list)-1].Version
}

// validate listenin 1'den başlayıp boşluksuz arttığını ve her motor için ifade olduğunu kontrol eder.
func validate(list []Migration) error {
	for i, m := range list {
		if m.Version != i+1 {
			return fmt.Errorf("migration sırası bozuk: %d. sırada sürüm %d", i+1, m.Version)
		}
		if m.Name == "" {
			return fmt.Errorf("migration %d adsız", m.Version)
		}
		if (len(m.MySQL) == 0 || len(m.Postgres) == 0) && m.Data == nil {
			return fmt.Errorf("migration %d her iki motor için de ifade içermeli", m.Version)
		}
		if m.Data != nil && len(m.MySQL) > 0 {
			// MySQL'de DDL işlemi örtük olarak bitirir; veri taşıması işlemsel kalmalı
			return fmt.Errorf("migration %d hem MySQL ifadesi hem veri taşıması içeremez", m.Version)
		}
	}
	return nil
}

// pending mevcut sürümden sonra uygulanacak migration'lar (sırayla).
func pending(list []Migration, current int) []Migration {
	var out []Migration
	for _, m := range list {
		if m.Version > current {
			out = append(out, m)
		}
	}
	return out
}

func init() {
	if err := validate(migrations); err != nil {
		panic(err)
	}
}

// Rebind "?" yer tutucularını PostgreSQL için $1, $2... yapar (diğer paketler
// için). Sorgu metninde (dize sabitlerinde) "?" geçmemelidir.
func Rebind(q string, pg bool) string { return rebind(q, pg) }

// rebind "?" yer tutucularını PostgreSQL için $1, $2... yapar. Sorgularımızda
// metin içinde "?" geçmez.
func rebind(q string, pg bool) string {
	if !pg {
		return q
	}
	out := make([]byte, 0, len(q)+8)
	n := 0
	for i := 0; i < len(q); i++ {
		if q[i] == '?' {
			n++
			out = append(out, '$')
			out = strconv.AppendInt(out, int64(n), 10)
			continue
		}
		out = append(out, q[i])
	}
	return string(out)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// currentVersion uygulanmış en yüksek sürüm (tablo yoksa 0).
func currentVersion(ctx context.Context, q querier, pg bool) (int, error) {
	var exists bool
	if pg {
		if err := q.QueryRowContext(ctx, "SELECT to_regclass('"+migrationsTable+"') IS NOT NULL").Scan(&exists); err != nil {
			return 0, err
		}
	} else {
		var n int
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", migrationsTable).Scan(&n); err != nil {
			return 0, err
		}
		exists = n > 0
	}
	if !exists {
		return 0, nil
	}
	var v int
	err := q.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM "+migrationsTable).Scan(&v)
	return v, err
}

func createMigrationsTable(pg bool) string {
	s := "CREATE TABLE IF NOT EXISTS " + migrationsTable + " (version INT NOT NULL PRIMARY KEY, name VARCHAR(200) NOT NULL, applied_at BIGINT NOT NULL)"
	if !pg {
		s += mysqlTableOpts
	}
	return s
}

// pgLockKey Kokpit migration kilidi (advisory lock veritabanı başınadır).
const pgLockKey int64 = 0x6b6f6b7069740001

const lockWait = 30 * time.Second

// discard bağlantıyı havuza geri vermeden kapatır: oturum kilidi kesin bırakılır.
func discard(c *sql.Conn) {
	c.Raw(func(any) error { return driver.ErrBadConn })
	c.Close()
}

// lock aynı veritabanında iki Kokpit'in aynı anda migration çalıştırmasını engeller.
// Kilit oturuma bağlıdır; bağlantı kapanınca bırakılır.
func lock(ctx context.Context, c *sql.Conn, pg bool) error {
	if pg {
		deadline := time.Now().Add(lockWait)
		for {
			var ok bool
			if err := c.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", pgLockKey).Scan(&ok); err != nil {
				return err
			}
			if ok {
				return nil
			}
			if time.Now().After(deadline) {
				return errBusy
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	var dbName sql.NullString
	if err := c.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&dbName); err != nil {
		return err
	}
	h := sha256.Sum256([]byte(dbName.String))
	var got sql.NullInt64
	if err := c.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", "kokpit_migrate_"+hex.EncodeToString(h[:8]), int(lockWait/time.Second)).Scan(&got); err != nil {
		return err
	}
	if !got.Valid || got.Int64 != 1 {
		return errBusy
	}
	return nil
}

var errBusy = &Error{Code: 409, Msg: "Başka bir Kokpit şu anda aynı veritabanında kurulum yapıyor; biraz sonra tekrar deneyin"}

// errNewer veritabanı bu sürümden daha yeni bir Kokpit ile kurulmuş.
func errNewer(cur, latest int) error {
	return &Error{Code: 409, Msg: fmt.Sprintf("Veritabanı daha yeni bir Kokpit sürümüyle kurulmuş (şema %d, bu sürüm %d); Kokpit'i güncelleyin", cur, latest)}
}

// ErrNoUserDirectory kullanıcı kimliği taşıması (migration 6) kullanıcı dizini olmadan çalışmaz.
var ErrNoUserDirectory = &Error{Code: 500, Msg: "Kullanıcı dizini bağlanmadığı için çalışma alanı veritabanı güncellenemiyor (kullanıcı kimlikleri taşıması)"}

// migrate bekleyen migration'ları kilit altında uygular ve son sürümü döner.
// PostgreSQL'de her migration (DDL dahil) tek işlemdedir; MySQL'de DDL işlemsel
// olmadığı için ifadeler sırayla çalışır ve sürüm hepsi başarılı olunca kaydedilir.
// Veri taşıması (Data) olan migration'lar her iki motorda da tek işlemdedir ve users
// (kullanıcı adı → kimlik) gerektirir; users nil ise hiçbir migration uygulanmaz.
func migrate(ctx context.Context, db *sql.DB, pg bool, list []Migration, now func() time.Time, users func() map[string]string) (int, error) {
	c, err := db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer discard(c)
	if err := lock(ctx, c, pg); err != nil {
		return 0, err
	}
	if _, err := c.ExecContext(ctx, createMigrationsTable(pg)); err != nil {
		return 0, fmt.Errorf("%s oluşturulamadı: %w", migrationsTable, err)
	}
	cur, err := currentVersion(ctx, c, pg) // kilit alındıktan sonra yeniden oku
	if err != nil {
		return 0, err
	}
	latest := latestOf(list)
	if cur > latest {
		return cur, errNewer(cur, latest)
	}
	record := rebind("INSERT INTO "+migrationsTable+" (version, name, applied_at) VALUES (?, ?, ?)", pg)
	todo := pending(list, cur)
	for _, m := range todo {
		if m.Data != nil && users == nil {
			return cur, ErrNoUserDirectory
		}
	}
	for _, m := range todo {
		if m.Data != nil {
			err = func() error {
				dir := users() // kilit altında, taşımadan hemen önce
				tx, err := c.BeginTx(ctx, nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				if pg {
					for _, s := range m.Postgres {
						if _, err := tx.ExecContext(ctx, s); err != nil {
							return err
						}
					}
				}
				if err := m.Data(ctx, tx, pg, dir); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, record, m.Version, m.Name, now().Unix()); err != nil {
					return err
				}
				return tx.Commit()
			}()
		} else if pg {
			err = func() error {
				tx, err := c.BeginTx(ctx, nil)
				if err != nil {
					return err
				}
				defer tx.Rollback()
				for _, s := range m.Postgres {
					if _, err := tx.ExecContext(ctx, s); err != nil {
						return err
					}
				}
				if _, err := tx.ExecContext(ctx, record, m.Version, m.Name, now().Unix()); err != nil {
					return err
				}
				return tx.Commit()
			}()
		} else {
			for _, s := range m.MySQL {
				if _, err = c.ExecContext(ctx, s); err != nil {
					break
				}
			}
			if err == nil {
				_, err = c.ExecContext(ctx, record, m.Version, m.Name, now().Unix())
			}
		}
		if err != nil {
			return cur, fmt.Errorf("migration %d (%s) uygulanamadı: %w", m.Version, m.Name, err)
		}
		cur = m.Version
	}
	return cur, nil
}

// isClosed havuz bu sırada kapatıldıysa (bağlantı düzenlendi) yeniden denemek için.
func isClosed(err error) bool {
	return err != nil && (errors.Is(err, sql.ErrConnDone) || err.Error() == "sql: database is closed")
}
