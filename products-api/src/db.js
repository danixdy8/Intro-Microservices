const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

const DB_BACKEND = (process.env.DB_BACKEND || 'sqlite').trim().toLowerCase();
const DB_PATH = process.env.DB_PATH || '/data/products.db';
const AWS_REGION = process.env.AWS_REGION || process.env.AWS_DEFAULT_REGION || 'us-east-1';
const DYNAMODB_TABLE = process.env.DYNAMODB_TABLE || 'products_table';
const DYNAMODB_ENDPOINT = process.env.DYNAMODB_ENDPOINT || '';

let sqliteDb = null;
let docClient = null;
let dynamoCommands = null;

function utcNow() {
  return new Date().toISOString().replace('T', ' ').slice(0, 19);
}

if (DB_BACKEND === 'dynamodb') {
  const { DynamoDBClient } = require('@aws-sdk/client-dynamodb');
  const {
    DynamoDBDocumentClient,
    PutCommand,
    GetCommand,
    ScanCommand,
    UpdateCommand,
    DeleteCommand,
  } = require('@aws-sdk/lib-dynamodb');

  const clientConfig = { region: AWS_REGION };
  if (DYNAMODB_ENDPOINT) {
    clientConfig.endpoint = DYNAMODB_ENDPOINT;
  }
  const client = new DynamoDBClient(clientConfig);
  docClient = DynamoDBDocumentClient.from(client);
  dynamoCommands = { PutCommand, GetCommand, ScanCommand, UpdateCommand, DeleteCommand };
} else {
  const Database = require('better-sqlite3');
  fs.mkdirSync(path.dirname(DB_PATH), { recursive: true });
  sqliteDb = new Database(DB_PATH);
  sqliteDb.pragma('journal_mode = WAL');
  sqliteDb.exec(`
    CREATE TABLE IF NOT EXISTS products (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      name TEXT NOT NULL,
      description TEXT NOT NULL DEFAULT '',
      price REAL NOT NULL,
      stock INTEGER NOT NULL DEFAULT 0,
      category TEXT NOT NULL DEFAULT 'General',
      created_at TEXT NOT NULL DEFAULT (datetime('now')),
      updated_at TEXT NOT NULL DEFAULT (datetime('now'))
    )
  `);
}

function normalizeSqliteRow(row) {
  if (!row) return null;
  return { ...row, id: String(row.id) };
}

async function countProducts() {
  if (DB_BACKEND === 'dynamodb') {
    const res = await docClient.send(
      new dynamoCommands.ScanCommand({
        TableName: DYNAMODB_TABLE,
        Select: 'COUNT',
      })
    );
    return res.Count || 0;
  }
  const { total } = sqliteDb.prepare('SELECT COUNT(*) AS total FROM products').get();
  return total;
}

async function createProduct({ name, description, price, stock, category }) {
  if (DB_BACKEND === 'dynamodb') {
    const now = utcNow();
    const item = {
      id: crypto.randomUUID(),
      name,
      description,
      price,
      stock,
      category,
      created_at: now,
      updated_at: now,
    };
    await docClient.send(
      new dynamoCommands.PutCommand({
        TableName: DYNAMODB_TABLE,
        Item: item,
      })
    );
    return item;
  }

  const info = sqliteDb
    .prepare('INSERT INTO products (name, description, price, stock, category) VALUES (?, ?, ?, ?, ?)')
    .run(name, description, price, stock, category);
  const created = sqliteDb.prepare('SELECT * FROM products WHERE id = ?').get(info.lastInsertRowid);
  return normalizeSqliteRow(created);
}

async function listProducts() {
  if (DB_BACKEND === 'dynamodb') {
    const res = await docClient.send(
      new dynamoCommands.ScanCommand({
        TableName: DYNAMODB_TABLE,
      })
    );
    const items = res.Items || [];
    items.sort((a, b) => String(a.created_at || '').localeCompare(String(b.created_at || '')));
    return items;
  }

  return sqliteDb.prepare('SELECT * FROM products ORDER BY id ASC').all().map(normalizeSqliteRow);
}

async function getProduct(rawId) {
  if (DB_BACKEND === 'dynamodb') {
    const res = await docClient.send(
      new dynamoCommands.GetCommand({
        TableName: DYNAMODB_TABLE,
        Key: { id: rawId },
      })
    );
    return res.Item || null;
  }

  const id = Number(rawId);
  if (!Number.isInteger(id)) {
    return { invalidId: true };
  }
  const row = sqliteDb.prepare('SELECT * FROM products WHERE id = ?').get(id);
  return normalizeSqliteRow(row);
}

async function updateProduct(rawId, updates) {
  if (DB_BACKEND === 'dynamodb') {
    const existing = await getProduct(rawId);
    if (!existing) return null;

    const nextName = updates.name !== undefined ? String(updates.name).trim() : existing.name;
    const nextDesc = updates.description !== undefined ? String(updates.description).trim() : existing.description;
    const nextPrice = updates.price !== undefined ? Number(updates.price) : existing.price;
    const nextStock = updates.stock !== undefined ? Number(updates.stock) : existing.stock;
    const nextCat = updates.category !== undefined ? String(updates.category).trim() : existing.category;

    if (!nextName || Number.isNaN(nextPrice) || nextPrice < 0 || !Number.isInteger(nextStock) || nextStock < 0) {
      return { invalidData: true };
    }

    const res = await docClient.send(
      new dynamoCommands.UpdateCommand({
        TableName: DYNAMODB_TABLE,
        Key: { id: rawId },
        UpdateExpression:
          'SET #n = :n, description = :d, price = :p, stock = :s, category = :c, updated_at = :u',
        ExpressionAttributeNames: { '#n': 'name' },
        ExpressionAttributeValues: {
          ':n': nextName,
          ':d': nextDesc,
          ':p': nextPrice,
          ':s': nextStock,
          ':c': nextCat,
          ':u': utcNow(),
        },
        ReturnValues: 'ALL_NEW',
      })
    );
    return res.Attributes;
  }

  const id = Number(rawId);
  if (!Number.isInteger(id)) {
    return { invalidId: true };
  }

  const existing = sqliteDb.prepare('SELECT * FROM products WHERE id = ?').get(id);
  if (!existing) return null;

  const nextName = updates.name !== undefined ? String(updates.name).trim() : existing.name;
  const nextDesc = updates.description !== undefined ? String(updates.description).trim() : existing.description;
  const nextPrice = updates.price !== undefined ? Number(updates.price) : existing.price;
  const nextStock = updates.stock !== undefined ? Number(updates.stock) : existing.stock;
  const nextCat = updates.category !== undefined ? String(updates.category).trim() : existing.category;

  if (!nextName || Number.isNaN(nextPrice) || nextPrice < 0 || !Number.isInteger(nextStock) || nextStock < 0) {
    return { invalidData: true };
  }

  sqliteDb
    .prepare(
      `UPDATE products
       SET name = ?, description = ?, price = ?, stock = ?, category = ?, updated_at = datetime('now')
       WHERE id = ?`
    )
    .run(nextName, nextDesc, nextPrice, nextStock, nextCat, id);

  const updated = sqliteDb.prepare('SELECT * FROM products WHERE id = ?').get(id);
  return normalizeSqliteRow(updated);
}

async function deleteProduct(rawId) {
  if (DB_BACKEND === 'dynamodb') {
    try {
      await docClient.send(
        new dynamoCommands.DeleteCommand({
          TableName: DYNAMODB_TABLE,
          Key: { id: rawId },
          ConditionExpression: 'attribute_exists(id)',
        })
      );
      return { deleted: true };
    } catch (err) {
      if (err.name === 'ConditionalCheckFailedException') {
        return { deleted: false };
      }
      throw err;
    }
  }

  const id = Number(rawId);
  if (!Number.isInteger(id)) {
    return { invalidId: true };
  }
  const info = sqliteDb.prepare('DELETE FROM products WHERE id = ?').run(id);
  return { deleted: info.changes > 0 };
}

module.exports = {
  DB_BACKEND,
  DB_PATH,
  AWS_REGION,
  DYNAMODB_TABLE,
  countProducts,
  createProduct,
  listProducts,
  getProduct,
  updateProduct,
  deleteProduct,
};
