-- Validate after migration 012 releases its exclusive table lock.
ALTER TABLE cully_entries VALIDATE CONSTRAINT cully_entries_entry_type_check;
ALTER TABLE cully_entries VALIDATE CONSTRAINT cully_entries_kind_check;
ALTER TABLE cully_entries VALIDATE CONSTRAINT cully_entries_status_check;
ALTER TABLE cully_entries VALIDATE CONSTRAINT cully_entries_source_check;
ALTER TABLE cully_entries VALIDATE CONSTRAINT cully_entries_confidence_check;
