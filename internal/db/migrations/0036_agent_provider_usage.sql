-- What each AI provider used per day (in the business time zone), for the user's optional daily
-- limits (ADR-0028): tokens as reported by the vendor, money as reported or estimated; calls
-- whose cost is not known count in tokens and in unpriced_calls, not in usd.
CREATE TABLE agent_provider_usage (
    provider_id    TEXT    NOT NULL,
    day            TEXT    NOT NULL,
    tokens         INTEGER NOT NULL DEFAULT 0,
    usd            REAL    NOT NULL DEFAULT 0,
    unpriced_calls INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (provider_id, day)
);
