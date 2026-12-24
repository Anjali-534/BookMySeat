-- Runs once when the Postgres volume is first created.
-- Separate database for `go test` so tests never touch dev data.
CREATE DATABASE bookmyseat_test OWNER bookmyseat;
