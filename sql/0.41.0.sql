-- Leaders of the musicians: they receive the list of the participants to the
-- rehearsals of the musicians. There can be several.
ALTER TABLE members ADD COLUMN music_lead INTEGER NOT NULL DEFAULT 0;
