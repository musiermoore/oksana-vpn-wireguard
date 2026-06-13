package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type Client struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	PrivateKey   string     `json:"-"`
	PublicKey    string     `json:"-"`
	PresharedKey string     `json:"-"`
	IPv4         string     `json:"address"`
	Enabled      bool       `json:"enabled"`
	ConfigPath   string     `json:"config_path"`
	Config       string     `json:"config,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	DisabledAt   *time.Time `json:"disabled_at,omitempty"`
}

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(path string) (*SQLiteRepository, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite db: %w", err)
	}

	return &SQLiteRepository{db: db}, nil
}

func (r *SQLiteRepository) Close() error {
	return r.db.Close()
}

func (r *SQLiteRepository) Init(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS clients (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    private_key TEXT NOT NULL,
    public_key TEXT NOT NULL,
    preshared_key TEXT NOT NULL,
    ipv4 TEXT NOT NULL UNIQUE,
    enabled INTEGER NOT NULL DEFAULT 1,
    config_path TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    disabled_at DATETIME
);`

	_, err := r.db.ExecContext(ctx, schema)
	return err
}

func (r *SQLiteRepository) CreateClient(ctx context.Context, client Client) (Client, error) {
	const query = `
INSERT INTO clients (name, private_key, public_key, preshared_key, ipv4, enabled, config_path, created_at, updated_at, disabled_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;`

	row := r.db.QueryRowContext(ctx, query,
		client.Name,
		client.PrivateKey,
		client.PublicKey,
		client.PresharedKey,
		client.IPv4,
		boolToInt(client.Enabled),
		client.ConfigPath,
		client.CreatedAt.UTC(),
		client.UpdatedAt.UTC(),
		client.DisabledAt,
	)

	if err := row.Scan(&client.ID); err != nil {
		return Client{}, err
	}

	return client, nil
}

func (r *SQLiteRepository) GetClientByName(ctx context.Context, name string) (Client, error) {
	const query = `
SELECT id, name, private_key, public_key, preshared_key, ipv4, enabled, config_path, created_at, updated_at, disabled_at
FROM clients
WHERE name = ?;`

	var client Client
	var enabled int
	var disabledAt sql.NullTime
	err := r.db.QueryRowContext(ctx, query, name).Scan(
		&client.ID,
		&client.Name,
		&client.PrivateKey,
		&client.PublicKey,
		&client.PresharedKey,
		&client.IPv4,
		&enabled,
		&client.ConfigPath,
		&client.CreatedAt,
		&client.UpdatedAt,
		&disabledAt,
	)
	if err != nil {
		return Client{}, err
	}

	client.Enabled = enabled == 1
	if disabledAt.Valid {
		client.DisabledAt = &disabledAt.Time
	}

	return client, nil
}

func (r *SQLiteRepository) DeleteClient(ctx context.Context, name string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM clients WHERE name = ?`, name)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}

	return nil
}

func (r *SQLiteRepository) UpdateClientState(ctx context.Context, name string, enabled bool, disabledAt *time.Time) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE clients SET enabled = ?, updated_at = ?, disabled_at = ? WHERE name = ?`,
		boolToInt(enabled),
		time.Now().UTC(),
		disabledAt,
		name,
	)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}

	return nil
}

func (r *SQLiteRepository) ListClients(ctx context.Context) ([]Client, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, private_key, public_key, preshared_key, ipv4, enabled, config_path, created_at, updated_at, disabled_at
FROM clients
ORDER BY created_at ASC;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clients []Client
	for rows.Next() {
		var client Client
		var enabled int
		var disabledAt sql.NullTime
		if err := rows.Scan(
			&client.ID,
			&client.Name,
			&client.PrivateKey,
			&client.PublicKey,
			&client.PresharedKey,
			&client.IPv4,
			&enabled,
			&client.ConfigPath,
			&client.CreatedAt,
			&client.UpdatedAt,
			&disabledAt,
		); err != nil {
			return nil, err
		}
		client.Enabled = enabled == 1
		if disabledAt.Valid {
			client.DisabledAt = &disabledAt.Time
		}
		clients = append(clients, client)
	}

	return clients, rows.Err()
}

func (r *SQLiteRepository) CountClients(ctx context.Context) (int, error) {
	var count int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *SQLiteRepository) ListAllocatedIPv4(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT ipv4 FROM clients`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var addresses []string
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		addresses = append(addresses, ip)
	}

	return addresses, rows.Err()
}

func (r *SQLiteRepository) Exists(ctx context.Context, name string) (bool, error) {
	var exists int
	if err := r.db.QueryRowContext(ctx, `SELECT 1 FROM clients WHERE name = ?`, name).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
