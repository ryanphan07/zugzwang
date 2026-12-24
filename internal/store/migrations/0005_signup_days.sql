-- First sign-ins per UTC day, for "N players signed in". It holds no ID, hash or
-- time of day, so it names nobody and stays when a player deletes their data. A
-- player who deletes and signs in again is counted again.
CREATE TABLE signup_days (
    day     date PRIMARY KEY,
    players integer NOT NULL CHECK (players > 0)
);

-- The accounts that exist today. Those deleted before this ran are not counted.
INSERT INTO signup_days (day, players)
SELECT (created_at AT TIME ZONE 'UTC')::date, count(*) FROM users GROUP BY 1;
