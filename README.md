# Arquitectura de Microservicios Multilenguaje: Local (Docker + SQLite) y Nube (AWS ECS Fargate + ECR + DynamoDB)

Implementación de cuatro microservicios independientes en **Python (FastAPI)**, **Java (Spring Boot)**, **Go (Gin)** y **JavaScript (Express)**. Cada API soporta selección dinámica de base de datos mediante variables de entorno (`DB_BACKEND`):
- **Entorno local (`DB_BACKEND=sqlite`):** cada servicio usa su propia base de datos **SQLite** aislada y persistida con volúmenes en **Docker Compose**.
- **Entorno nube (`DB_BACKEND=dynamodb`):** cada servicio se despliega en **Amazon ECS con AWS Fargate** usando imágenes en **Amazon ECR**, conectándose a su propia tabla en **Amazon DynamoDB** y enviando registros a **CloudWatch Logs**.

---

## Arquitectura General

| Servicio | Lenguaje / Framework | Puerto | Base de Datos Local (`sqlite`) | Tabla en AWS (`dynamodb`) | Volumen Local |
| :--- | :--- | :---: | :--- | :--- | :--- |
| `users-api` | Python · FastAPI | `8000` | `/data/users.db` | `users_table` | `users_data` |
| `auth-api` | Java · Spring Boot | `8001` | `/data/auth.db` | `auth_table` | `auth_data` |
| `orders-api` | Go · Gin | `8002` | `/data/orders.db` | `orders_table` | `orders_data` |
| `products-api` | JavaScript · Express | `8003` | `/data/products.db` | `products_table` | `products_data` |

---

## Estructura del Repositorio

- `docker-compose.yml`: Orquestación local de los 4 contenedores con `DB_BACKEND=sqlite`, puertos y 4 volúmenes independientes.
- `users-api/`: API en Python/FastAPI (`Dockerfile`, `requirements.txt`, `app/`).
- `auth-api/`: API en Java/Spring Boot (`Dockerfile`, `pom.xml`, `src/`).
- `orders-api/`: API en Go/Gin (`Dockerfile`, `go.mod`, `main.go`).
- `products-api/`: API en JavaScript/Express (`Dockerfile`, `package.json`, `src/`).
- `aws/`: Configuraciones para el despliegue en AWS:
  - `aws/iam-dynamodb-policy.json`: Política IAM de mínimo privilegio para las 4 tablas DynamoDB.
  - `aws/task-definitions/`: Definiciones de tarea JSON para AWS ECS Fargate.
  - `aws/GUIA_DESPLIEGUE_AWS.md`: Guía completa paso a paso para ECR, DynamoDB, IAM, ECS Fargate y CloudWatch.

---

## Parte A. Ejecución Local con Docker Compose (SQLite)

### 1. Construir y levantar los 4 microservicios

```bash
docker compose up --build -d
```

### 2. Comprobar estado y logs

```bash
docker compose ps
docker compose logs -f
```

### 3. Detener los servicios (conservando los volúmenes SQLite)

```bash
docker compose down
```

---

## Parte B. Despliegue en AWS (ECR + ECS Fargate + DynamoDB)

Cada microservicio selecciona **Amazon DynamoDB** automáticamente cuando se configura:

```text
DB_BACKEND=dynamodb
AWS_REGION=<tu_region>
DYNAMODB_TABLE=<nombre_de_tabla>
```

> **Seguridad:** No se almacenan credenciales ni claves de AWS en el repositorio. Las tareas en ECS Fargate obtienen permisos mediante un **IAM Task Role** (`ecsMicroservicesDynamoRole`).

Sigue la guía detallada en [**aws/GUIA_DESPLIEGUE_AWS.md**](./aws/GUIA_DESPLIEGUE_AWS.md) para:
1. Crear las 4 tablas en DynamoDB (`users_table`, `auth_table`, `orders_table`, `products_table`) con clave de partición `id` (`String`).
2. Configurar los roles IAM (`ecsTaskExecutionRole` y `ecsMicroservicesDynamoRole`).
3. Subir las 4 imágenes Docker a **Amazon ECR**.
4. Registrar las definiciones de tarea de `aws/task-definitions/` y desplegar los 4 servicios en **Amazon ECS Fargate**.
5. Validar persistencia, puertos (`8000`–`8003`) y logs en **CloudWatch**.

---

## Pruebas de Endpoints

*(En AWS reemplaza `localhost` por la IP pública asignada a la tarea Fargate de cada servicio).*

### Users API — Python / FastAPI (`:8000`)

```bash
# Estado del servicio y backend activo
curl http://localhost:8000/health

# Registrar usuario
curl -X POST http://localhost:8000/users \
  -H "Content-Type: application/json" \
  -d '{"name":"Ana Torres","email":"ana@example.com","password":"secret123","role":"engineer"}'

# Consultar lista de usuarios
curl http://localhost:8000/users

# Consultar usuario por ID
curl http://localhost:8000/users/1

# Actualizar usuario
curl -X PUT http://localhost:8000/users/1 \
  -H "Content-Type: application/json" \
  -d '{"name":"Ana Torres Actualizada","email":"ana@example.com","role":"lead"}'

# Eliminar usuario
curl -X DELETE http://localhost:8000/users/1
```

### Auth API — Java / Spring Boot (`:8001`)

Credenciales precargadas automáticamente tanto en `auth.db` como en `auth_table`:
- `admin@example.com` / `admin123`
- `user@example.com` / `user123`

```bash
# Verificar estado de la API
curl http://localhost:8001/auth/status

# Login con credenciales válidas (HTTP 200)
curl -X POST http://localhost:8001/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin@example.com","password":"admin123"}'

# Login con credenciales inválidas (HTTP 401)
curl -X POST http://localhost:8001/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin@example.com","password":"incorrecta"}'

# Registrar nueva credencial
curl -X POST http://localhost:8001/auth/register \
  -H "Content-Type: application/json" \
  -d '{"username":"nuevo@example.com","password":"clave123"}'

# Consultar sesiones registradas
curl http://localhost:8001/auth/sessions
```

### Orders API — Go / Gin (`:8002`)

```bash
# Estado del servicio
curl http://localhost:8002/health

# Crear pedido
curl -X POST http://localhost:8002/orders \
  -H "Content-Type: application/json" \
  -d '{"customer_name":"Carlos Vega","product_summary":"Teclado Mecánico","quantity":2,"total":238.00}'

# Consultar todos los pedidos
curl http://localhost:8002/orders

# Consultar pedido por ID
curl http://localhost:8002/orders/1

# Actualizar estado del pedido (PENDING, PROCESSING, SHIPPED, DELIVERED, CANCELLED)
curl -X PATCH http://localhost:8002/orders/1/status \
  -H "Content-Type: application/json" \
  -d '{"status":"SHIPPED"}'

# Eliminar pedido
curl -X DELETE http://localhost:8002/orders/1
```

### Products API — JavaScript / Express (`:8003`)

```bash
# Estado del servicio
curl http://localhost:8003/health

# Registrar producto
curl -X POST http://localhost:8003/products \
  -H "Content-Type: application/json" \
  -d '{"name":"Monitor 27 QHD","description":"Panel IPS 144Hz","price":329.99,"stock":15,"category":"Monitores"}'

# Consultar lista de productos
curl http://localhost:8003/products

# Consultar producto por ID
curl http://localhost:8003/products/1

# Actualizar producto
curl -X PUT http://localhost:8003/products/1 \
  -H "Content-Type: application/json" \
  -d '{"name":"Monitor 27 QHD Pro","description":"Panel IPS 165Hz","price":349.99,"stock":12,"category":"Monitores"}'

# Eliminar producto
curl -X DELETE http://localhost:8003/products/1
```
