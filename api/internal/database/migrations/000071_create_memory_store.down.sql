ALTER TABLE memory_files DROP CONSTRAINT IF EXISTS memory_files_current_version_fk;
DROP TABLE IF EXISTS memory_file_versions;
DROP TABLE IF EXISTS memory_files;
