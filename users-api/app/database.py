import os
import sqlite3
import uuid
from datetime import datetime, timezone
from pathlib import Path
from typing import Optional

import boto3
from boto3.dynamodb.conditions import Attr
from botocore.exceptions import ClientError

DB_BACKEND = os.getenv("DB_BACKEND", "sqlite").strip().lower()
DB_PATH = os.getenv("DB_PATH", "/data/users.db")
AWS_REGION = os.getenv("AWS_REGION", os.getenv("AWS_DEFAULT_REGION", "us-east-1"))
DYNAMODB_TABLE = os.getenv("DYNAMODB_TABLE", "users_table")
DYNAMODB_ENDPOINT = os.getenv("DYNAMODB_ENDPOINT")


class DuplicateEmailError(Exception):
    pass


def _utc_now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S")


def _get_sqlite_conn() -> sqlite3.Connection:
    Path(DB_PATH).parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(DB_PATH)
    conn.row_factory = sqlite3.Row
    return conn


def _get_dynamo_table():
    kwargs = {"region_name": AWS_REGION}
    if DYNAMODB_ENDPOINT:
        kwargs["endpoint_url"] = DYNAMODB_ENDPOINT
    resource = boto3.resource("dynamodb", **kwargs)
    return resource.Table(DYNAMODB_TABLE)


def init_db() -> None:
    if DB_BACKEND == "dynamodb":
        # En AWS la tabla ya existe en DynamoDB; verificamos acceso básico sin fallar si es local.
        return
    with _get_sqlite_conn() as conn:
        conn.execute(
            """
            CREATE TABLE IF NOT EXISTS users (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL,
                email TEXT NOT NULL UNIQUE,
                password_hash TEXT NOT NULL,
                role TEXT NOT NULL DEFAULT 'user',
                created_at TEXT NOT NULL DEFAULT (datetime('now')),
                updated_at TEXT NOT NULL DEFAULT (datetime('now'))
            )
            """
        )
        conn.commit()


def _serialize_sqlite(row: sqlite3.Row) -> dict:
    return {
        "id": str(row["id"]),
        "name": row["name"],
        "email": row["email"],
        "role": row["role"],
        "created_at": row["created_at"],
        "updated_at": row["updated_at"],
    }


def _serialize_dynamo(item: dict) -> dict:
    return {
        "id": str(item["id"]),
        "name": item["name"],
        "email": item["email"],
        "role": item.get("role", "user"),
        "created_at": item["created_at"],
        "updated_at": item["updated_at"],
    }


def count_users() -> int:
    if DB_BACKEND == "dynamodb":
        table = _get_dynamo_table()
        resp = table.scan(Select="COUNT")
        return int(resp.get("Count", 0))
    with _get_sqlite_conn() as conn:
        return int(conn.execute("SELECT COUNT(*) AS total FROM users").fetchone()["total"])


def create_user(name: str, email: str, password_hash: str, role: str) -> dict:
    if DB_BACKEND == "dynamodb":
        table = _get_dynamo_table()
        existing = table.scan(FilterExpression=Attr("email").eq(email))
        if existing.get("Items"):
            raise DuplicateEmailError("Ya existe un usuario con ese correo electrónico")
        now = _utc_now()
        item = {
            "id": str(uuid.uuid4()),
            "name": name,
            "email": email,
            "password_hash": password_hash,
            "role": role,
            "created_at": now,
            "updated_at": now,
        }
        table.put_item(Item=item)
        return _serialize_dynamo(item)

    try:
        with _get_sqlite_conn() as conn:
            cursor = conn.execute(
                """
                INSERT INTO users (name, email, password_hash, role)
                VALUES (?, ?, ?, ?)
                """,
                (name, email, password_hash, role),
            )
            conn.commit()
            row = conn.execute("SELECT * FROM users WHERE id = ?", (cursor.lastrowid,)).fetchone()
            return _serialize_sqlite(row)
    except sqlite3.IntegrityError as exc:
        raise DuplicateEmailError("Ya existe un usuario con ese correo electrónico") from exc


def list_users() -> list[dict]:
    if DB_BACKEND == "dynamodb":
        table = _get_dynamo_table()
        items = table.scan().get("Items", [])
        items.sort(key=lambda x: x.get("created_at", ""))
        return [_serialize_dynamo(i) for i in items]

    with _get_sqlite_conn() as conn:
        rows = conn.execute("SELECT * FROM users ORDER BY id ASC").fetchall()
    return [_serialize_sqlite(r) for r in rows]


def get_user(user_id: str) -> Optional[dict]:
    if DB_BACKEND == "dynamodb":
        table = _get_dynamo_table()
        resp = table.get_item(Key={"id": user_id})
        item = resp.get("Item")
        return _serialize_dynamo(item) if item else None

    if not user_id.isdigit():
        return None
    with _get_sqlite_conn() as conn:
        row = conn.execute("SELECT * FROM users WHERE id = ?", (int(user_id),)).fetchone()
    return _serialize_sqlite(row) if row else None


def update_user(
    user_id: str,
    name: Optional[str],
    email: Optional[str],
    password_hash: Optional[str],
    role: Optional[str],
) -> Optional[dict]:
    if DB_BACKEND == "dynamodb":
        table = _get_dynamo_table()
        existing = table.get_item(Key={"id": user_id}).get("Item")
        if not existing:
            return None

        next_name = name if name is not None else existing["name"]
        next_email = email if email is not None else existing["email"]
        next_role = role if role is not None else existing.get("role", "user")
        next_hash = password_hash if password_hash is not None else existing["password_hash"]

        if next_email != existing["email"]:
            dup = table.scan(FilterExpression=Attr("email").eq(next_email) & Attr("id").ne(user_id))
            if dup.get("Items"):
                raise DuplicateEmailError("El correo electrónico ya pertenece a otro usuario")

        now = _utc_now()
        table.update_item(
            Key={"id": user_id},
            UpdateExpression="SET #n = :n, email = :e, password_hash = :p, #r = :r, updated_at = :u",
            ExpressionAttributeNames={"#n": "name", "#r": "role"},
            ExpressionAttributeValues={
                ":n": next_name,
                ":e": next_email,
                ":p": next_hash,
                ":r": next_role,
                ":u": now,
            },
        )
        updated = table.get_item(Key={"id": user_id}).get("Item")
        return _serialize_dynamo(updated)

    if not user_id.isdigit():
        return None
    uid = int(user_id)
    with _get_sqlite_conn() as conn:
        existing = conn.execute("SELECT * FROM users WHERE id = ?", (uid,)).fetchone()
        if not existing:
            return None

        next_name = name if name is not None else existing["name"]
        next_email = email if email is not None else existing["email"]
        next_role = role if role is not None else existing["role"]
        next_hash = password_hash if password_hash is not None else existing["password_hash"]

        try:
            conn.execute(
                """
                UPDATE users
                SET name = ?, email = ?, password_hash = ?, role = ?, updated_at = datetime('now')
                WHERE id = ?
                """,
                (next_name, next_email, next_hash, next_role, uid),
            )
            conn.commit()
            updated = conn.execute("SELECT * FROM users WHERE id = ?", (uid,)).fetchone()
            return _serialize_sqlite(updated)
        except sqlite3.IntegrityError as exc:
            raise DuplicateEmailError("El correo electrónico ya pertenece a otro usuario") from exc


def delete_user(user_id: str) -> bool:
    if DB_BACKEND == "dynamodb":
        table = _get_dynamo_table()
        try:
            table.delete_item(
                Key={"id": user_id},
                ConditionExpression="attribute_exists(id)",
            )
            return True
        except ClientError as exc:
            if exc.response["Error"]["Code"] == "ConditionalCheckFailedException":
                return False
            raise

    if not user_id.isdigit():
        return False
    with _get_sqlite_conn() as conn:
        cursor = conn.execute("DELETE FROM users WHERE id = ?", (int(user_id),))
        conn.commit()
    return cursor.rowcount > 0
