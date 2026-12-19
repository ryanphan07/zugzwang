-- Sign-in, imported games and personal profiles (D79). Every row that belongs to
-- a player hangs off users with ON DELETE CASCADE, so deleting the user row is
-- the whole of "delete my data", and an import that is still running cannot
-- write rows for a player who has left.

CREATE TABLE users (
    lichess_id text PRIMARY KEY, -- Lichess's lowercase account id
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    id_hash    bytea PRIMARY KEY, -- sha256 of the cookie's value
    user_id    text NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE tokens (
    user_id    text PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    sealed     bytea NOT NULL, -- AES-256-GCM: nonce, then ciphertext
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- The parser's player-game row (internal/features.Row) for one user's history.
-- Both players' rows are kept, because a game's estimated end needs both clocks
-- (D29, D34). The key is D20's (game_id, color) within a user and a site.
CREATE TABLE games (
    user_id            text NOT NULL REFERENCES users ON DELETE CASCADE,
    site               text NOT NULL CHECK (site IN ('lichess', 'chesscom')),
    game_id            text NOT NULL,
    utc_start          timestamptz NOT NULL,
    speed              text NOT NULL,
    base_seconds       integer NOT NULL,
    increment_seconds  integer NOT NULL,
    player_key         text NOT NULL,
    opponent_key       text NOT NULL,
    color              text NOT NULL CHECK (color IN ('white', 'black')),
    rating             integer NOT NULL,
    opponent_rating    integer NOT NULL,
    rating_diff        integer,
    score              double precision NOT NULL,
    termination        text NOT NULL,
    eco                text NOT NULL,
    opening            text NOT NULL,
    plies              integer NOT NULL,
    clock_start_s      integer,
    clock_end_s        integer,
    min_clock_fraction double precision,
    moves_under_10pct  integer NOT NULL,
    lost_on_time       boolean NOT NULL,
    mated              boolean NOT NULL,
    moves_san          text NOT NULL,
    PRIMARY KEY (user_id, site, game_id, color)
);

-- One row per cell of internal/tilt.Cells. Raw values only: shrinkage happens
-- when a page is rendered, so filling cohort_curves needs no recomputation.
CREATE TABLE profiles (
    user_id     text NOT NULL REFERENCES users ON DELETE CASCADE,
    site        text NOT NULL CHECK (site IN ('lichess', 'chesscom')),
    speed_class text NOT NULL,
    dimension   text NOT NULL CHECK (dimension IN ('streak', 'gap')),
    band        text NOT NULL,
    games       integer NOT NULL,
    mean        double precision NOT NULL,
    variance    double precision NOT NULL,
    computed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, site, speed_class, dimension, band)
);

-- Population values per cell (D80). Empty until the holdout confirmation; Z3-S3 fills it.
CREATE TABLE cohort_curves (
    speed_class text NOT NULL,
    dimension   text NOT NULL CHECK (dimension IN ('streak', 'gap')),
    band        text NOT NULL,
    mu          double precision NOT NULL,
    tau2        double precision NOT NULL CHECK (tau2 >= 0),
    PRIMARY KEY (speed_class, dimension, band)
);
