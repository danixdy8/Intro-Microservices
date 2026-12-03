const express = require('express');
const {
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
} = require('./db');

const app = express();
const PORT = Number(process.env.PORT) || 8003;

app.use(express.json());

app.get('/health', async (_req, res) => {
  try {
    const records = await countProducts();
    res.json({
      service: 'products-api',
      language: 'JavaScript / Express',
      status: 'UP',
      backend: DB_BACKEND,
      database: DB_BACKEND === 'dynamodb' ? DYNAMODB_TABLE : DB_PATH,
      region: DB_BACKEND === 'dynamodb' ? AWS_REGION : 'local',
      records,
    });
  } catch (err) {
    res.status(500).json({ status: 'ERROR', error: err.message });
  }
});

app.post('/products', async (req, res) => {
  try {
    const { name, description = '', price, stock = 0, category = 'General' } = req.body || {};

    if (!name || typeof price !== 'number' || Number.isNaN(price) || price < 0) {
      return res.status(400).json({ error: 'Debe proporcionar name y un price numérico válido (>= 0)' });
    }
    if (typeof stock !== 'number' || !Number.isInteger(stock) || stock < 0) {
      return res.status(400).json({ error: 'El stock debe ser un número entero mayor o igual a 0' });
    }

    const created = await createProduct({
      name: String(name).trim(),
      description: String(description).trim(),
      price,
      stock,
      category: String(category).trim(),
    });
    return res.status(201).json({ message: 'Producto registrado correctamente', data: created });
  } catch (err) {
    return res.status(500).json({ error: err.message });
  }
});

app.get('/products', async (_req, res) => {
  try {
    const rows = await listProducts();
    res.json({ total: rows.length, data: rows });
  } catch (err) {
    res.status(500).json({ error: err.message });
  }
});

app.get('/products/:id', async (req, res) => {
  try {
    const result = await getProduct(req.params.id);
    if (result && result.invalidId) {
      return res.status(400).json({ error: 'ID de producto inválido' });
    }
    if (!result) {
      return res.status(404).json({ error: `Producto con ID ${req.params.id} no encontrado` });
    }
    return res.json({ data: result });
  } catch (err) {
    return res.status(500).json({ error: err.message });
  }
});

app.put('/products/:id', async (req, res) => {
  try {
    const result = await updateProduct(req.params.id, req.body || {});
    if (result && result.invalidId) {
      return res.status(400).json({ error: 'ID de producto inválido' });
    }
    if (result && result.invalidData) {
      return res.status(400).json({ error: 'Datos de actualización inválidos' });
    }
    if (!result) {
      return res.status(404).json({ error: `Producto con ID ${req.params.id} no encontrado` });
    }
    return res.json({ message: 'Producto actualizado correctamente', data: result });
  } catch (err) {
    return res.status(500).json({ error: err.message });
  }
});

app.delete('/products/:id', async (req, res) => {
  try {
    const result = await deleteProduct(req.params.id);
    if (result.invalidId) {
      return res.status(400).json({ error: 'ID de producto inválido' });
    }
    if (!result.deleted) {
      return res.status(404).json({ error: `Producto con ID ${req.params.id} no encontrado` });
    }
    return res.json({ message: `Producto ${req.params.id} eliminado correctamente`, deleted_id: req.params.id });
  } catch (err) {
    return res.status(500).json({ error: err.message });
  }
});

app.listen(PORT, '0.0.0.0', () => {
  console.log(`Products API (Node/Express) escuchando en :${PORT} usando backend=${DB_BACKEND}`);
});
