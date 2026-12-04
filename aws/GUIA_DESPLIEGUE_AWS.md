# Guía Paso a Paso: Despliegue en AWS (ECR + ECS Fargate + DynamoDB + CloudWatch)

Esta guía te acompaña paso a paso para cumplir con las **Partes 2, 3, 4 (Opción B: Amazon DynamoDB) y 5** de la actividad, así como con la grabación del video demostrativo.

> **Importante de seguridad:** Nunca subas tu `Access Key`, `Secret Key`, ni IDs privados si tu repositorio es público. Las variables de entorno en AWS Fargate no contienen credenciales; las tareas obtienen permisos mediante **IAM Task Roles**.

---

## Arquitectura en la Nube (AWS)

- **Amazon ECR:** Almacena las 4 imágenes Docker (`users-api`, `auth-api`, `orders-api`, `products-api`).
- **Amazon ECS (Fargate):** Ejecuta los 4 servicios independientes sin administrar servidores EC2.
- **Amazon DynamoDB:** 4 tablas independientes en modo *On-Demand* (pago por uso / capa gratuita):
  - `users_table` (Partition Key: `id` String)
  - `auth_table` (Partition Key: `id` String)
  - `orders_table` (Partition Key: `id` String)
  - `products_table` (Partition Key: `id` String)
- **Amazon CloudWatch Logs:** Registra la salida estándar de los 4 contenedores (`/ecs/users-api`, `/ecs/auth-api`, `/ecs/orders-api`, `/ecs/products-api`).

---

## Paso 1: Crear las 4 Tablas en Amazon DynamoDB

Puedes hacerlo desde la **Consola de AWS -> DynamoDB -> Tables -> Create table**:

Crea 4 tablas con esta configuración exacta:
1. **Tabla 1:**
   - **Table name:** `users_table`
   - **Partition key:** `id` (Tipo: `String`)
   - **Table settings:** `Default settings` (o `On-demand`).
2. **Tabla 2:**
   - **Table name:** `auth_table`
   - **Partition key:** `id` (Tipo: `String`)
3. **Tabla 3:**
   - **Table name:** `orders_table`
   - **Partition key:** `id` (Tipo: `String`)
4. **Tabla 4:**
   - **Table name:** `products_table`
   - **Partition key:** `id` (Tipo: `String`)

*(Opcional por AWS CLI)*:
```bash
REGION="us-east-1"
for TABLE in users_table auth_table orders_table products_table; do
  aws dynamodb create-table \
    --table-name $TABLE \
    --attribute-definitions AttributeName=id,AttributeType=S \
    --key-schema AttributeName=id,KeyType=HASH \
    --billing-mode PAY_PER_REQUEST \
    --region $REGION
done
```

---

## Paso 2: Configurar Roles IAM para ECS Fargate

Necesitas dos roles en **IAM -> Roles**:

### 2.1. `ecsTaskExecutionRole` (para descargar imágenes de ECR y escribir logs en CloudWatch)
1. Si ya existe en tu cuenta (AWS suele crearlo automáticamente la primera vez que usas ECS), ábrelo en **IAM -> Roles -> `ecsTaskExecutionRole`**.
2. Si no existe, créalo con **Trusted entity:** AWS Service -> **Elastic Container Service** -> **Elastic Container Service Task**, y adjunta `AmazonECSTaskExecutionRolePolicy`.
3. **Importante (`logs:CreateLogGroup`):** la política administrada `AmazonECSTaskExecutionRolePolicy` **no** incluye permiso para crear Log Groups automáticamente. Tienes dos opciones:
   - **Opción recomendada:** dentro de `ecsTaskExecutionRole` -> **Add permissions -> Create inline policy -> JSON**, agrega:
     ```json
     {
       "Version": "2012-10-17",
       "Statement": [
         {
           "Effect": "Allow",
           "Action": "logs:CreateLogGroup",
           "Resource": "*"
         }
       ]
     }
     ```
   - **Alternativa:** crear manualmente en **CloudWatch -> Log groups** (en tu misma región, ej. `us-east-2`) los 4 grupos: `/ecs/users-api`, `/ecs/auth-api`, `/ecs/orders-api`, `/ecs/products-api`.

### 2.2. `ecsMicroservicesDynamoRole` (Task Role para que las 4 APIs lean y escriban en DynamoDB)
1. Ve a **IAM -> Policies -> Create policy -> JSON**.
2. Pega el contenido de [`aws/iam-dynamodb-policy.json`](./iam-dynamodb-policy.json) reemplazando `<AWS_REGION>` (ej. `us-east-2`) y `<AWS_ACCOUNT_ID>` (tu ID de cuenta de 12 dígitos).
3. Nómbrala `MicroservicesDynamoDBPolicy`.
4. Ve a **IAM -> Roles -> Create role**:
   - **Trusted entity:** AWS Service -> **Elastic Container Service** -> **Elastic Container Service Task** (¡asegúrate de elegir la opción que termina en **Task**!).
   - Adjunta la política `MicroservicesDynamoDBPolicy`.
   - **Role name:** `ecsMicroservicesDynamoRole`.
5. Verifica en la pestaña **Trust relationships** del rol que el `Service` sea exactamente `ecs-tasks.amazonaws.com`:
   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Effect": "Allow",
         "Principal": { "Service": "ecs-tasks.amazonaws.com" },
         "Action": "sts:AssumeRole"
       }
     ]
   }
   ```

---

## Paso 3: Crear Repositorios y Subir Imágenes a Amazon ECR

### 3.1. En la Consola de AWS (ECR -> Repositories -> Create repository)
Crea 4 repositorios privados:
- `users-api`
- `auth-api`
- `orders-api`
- `products-api`

### 3.2. Desde tu terminal (PowerShell) con AWS CLI instalado
Reemplaza `<AWS_ACCOUNT_ID>` y `<AWS_REGION>` (ej. `us-east-1`):

```powershell
$ACCOUNT_ID = "<AWS_ACCOUNT_ID>"
$REGION = "us-east-1"
$ECR_URI = "$ACCOUNT_ID.dkr.ecr.$REGION.amazonaws.com"

# 1. Autenticar Docker con Amazon ECR
aws ecr get-login-password --region $REGION | docker login --username AWS --password-stdin $ECR_URI

# 2. Construir, etiquetar y subir las 4 imágenes
$services = @("users-api", "auth-api", "orders-api", "products-api")
foreach ($svc in $services) {
    docker build -t $svc ./$svc
    docker tag "${svc}:latest" "${ECR_URI}/${svc}:latest"
    docker push "${ECR_URI}/${svc}:latest"
}
```

Verifica en **Amazon ECR -> Repositories** que cada repositorio tenga su imagen con tag `latest`.

---

## Paso 4: Crear el Clúster ECS y Grupo de Seguridad

### 4.1. Crear Clúster ECS
1. Ve a **Amazon ECS -> Clusters -> Create cluster**.
2. **Cluster name:** `microservices-cluster`
3. **Infrastructure:** Selecciona **AWS Fargate (serverless)**.
4. Haz clic en **Create**.

### 4.2. Crear Security Group para exponer los puertos 8000–8003
1. Ve a **EC2 -> Security Groups -> Create security group**.
2. **Name:** `ecs-microservices-sg`
3. **VPC:** Tu VPC por defecto (`default`).
4. **Inbound rules (Reglas de entrada):** Agrega 4 reglas **Custom TCP**:
   - Puerto `8000` -> Source: `0.0.0.0/0` (Users API)
   - Puerto `8001` -> Source: `0.0.0.0/0` (Auth API)
   - Puerto `8002` -> Source: `0.0.0.0/0` (Orders API)
   - Puerto `8003` -> Source: `0.0.0.0/0` (Products API)
5. **Outbound rules:** Deja todo permitido (`All traffic` -> `0.0.0.0/0`) para que las tareas puedan conectarse a ECR y DynamoDB por HTTPS.

---

## Paso 5: Crear las 4 Definiciones de Tarea (Task Definitions)

En [`aws/task-definitions/`](./task-definitions/) tienes los 4 JSON listos (`users-api-task.json`, `auth-api-task.json`, `orders-api-task.json`, `products-api-task.json`).

En **ECS -> Task definitions -> Create new task definition** (o `Create new task definition with JSON`):
1. Copia el JSON correspondiente y reemplaza `<AWS_ACCOUNT_ID>` y `<AWS_REGION>`.
2. Verifica que cada tarea tenga:
   - **Launch type:** `AWS Fargate`
   - **OS/Architecture:** `Linux/X86_64`
   - **Task role:** `ecsMicroservicesDynamoRole`
   - **Task execution role:** `ecsTaskExecutionRole`
   - **Variables de entorno clave:**
     - `users-api`: `DB_BACKEND=dynamodb`, `AWS_REGION=<tu_region>`, `DYNAMODB_TABLE=users_table` (Puerto `8000`)
     - `auth-api`: `DB_BACKEND=dynamodb`, `AWS_REGION=<tu_region>`, `DYNAMODB_TABLE=auth_table` (Puerto `8001`)
     - `orders-api`: `DB_BACKEND=dynamodb`, `AWS_REGION=<tu_region>`, `DYNAMODB_TABLE=orders_table`, `PORT=8002` (Puerto `8002`)
     - `products-api`: `DB_BACKEND=dynamodb`, `AWS_REGION=<tu_region>`, `DYNAMODB_TABLE=products_table`, `PORT=8003` (Puerto `8003`)
   - **Logs:** Activado en CloudWatch (`/ecs/<servicio>`).

---

## Paso 6: Crear los 4 Servicios en ECS Fargate

Dentro de tu clúster `microservices-cluster`, haz clic en **Services -> Create** una vez por cada microservicio:

1. **Compute options:** `Launch type` -> `FARGATE`.
2. **Application type:** `Service`.
3. **Task definition:** Selecciona la familia (`users-api-task`, etc.).
4. **Service name:** `users-api-service` (y `auth-api-service`, `orders-api-service`, `products-api-service`).
5. **Desired tasks:** `1`.
6. **Networking:**
   - **VPC:** Default VPC.
   - **Subnets:** Selecciona las subredes públicas.
   - **Security group:** Selecciona `ecs-microservices-sg`.
   - **Public IP:** **Turned on (ACTIVADA)** para poder acceder por IP pública desde tu navegador / PowerShell / Postman.
7. Haz clic en **Create**.

Una vez en estado **Running**, entra a cada servicio -> pestaña **Tasks** -> haz clic en el ID de la tarea -> copia su **Public IP** (cada servicio tendrá su IP pública).

---

## Paso 7: Validación en AWS (Para tu Video Demostrativo)

Supongamos que las IPs públicas asignadas son `<IP_USERS>`, `<IP_AUTH>`, `<IP_ORDERS>`, `<IP_PRODUCTS>`:

1. **Verificar `/health` y que indique `"backend": "dynamodb"`:**
   ```powershell
   Invoke-RestMethod "http://<IP_USERS>:8000/health"
   Invoke-RestMethod "http://<IP_AUTH>:8001/auth/status"
   Invoke-RestMethod "http://<IP_ORDERS>:8002/health"
   Invoke-RestMethod "http://<IP_PRODUCTS>:8003/health"
   ```
2. **Probar CRUD en cada API y mostrar los registros en DynamoDB (Consola AWS -> DynamoDB -> Explore table items):**
   - `POST http://<IP_USERS>:8000/users`
   - `POST http://<IP_AUTH>:8001/auth/login` (con `admin@example.com` / `admin123`)
   - `POST http://<IP_ORDERS>:8002/orders`
   - `POST http://<IP_PRODUCTS>:8003/products`
3. **Probar persistencia al reemplazar una tarea Fargate:**
   - En ECS, entra a una tarea en ejecución y haz clic en **Stop task**.
   - El servicio Fargate levantará automáticamente una nueva tarea con un nuevo contenedor.
   - Consulta `GET` con la nueva IP pública de esa tarea y comprueba que todos los registros siguen intactos en DynamoDB.
4. **Mostrar logs en CloudWatch:**
   - Ve a **CloudWatch -> Log groups** (`/ecs/users-api`, `/ecs/auth-api`, `/ecs/orders-api`, `/ecs/products-api`) y muestra las peticiones registradas.

---

## Paso 8: Limpieza de Recursos al Terminar (¡Muy Importante!)

Para evitar cargos innecesarios después de grabar tu video y validar la entrega:
1. En **ECS -> Clusters -> microservices-cluster**:
   - Actualiza los 4 servicios a `Desired tasks = 0` y elimínalos (**Delete service**).
   - Elimina el clúster (**Delete cluster**).
2. En **Amazon ECR -> Repositories**: elimina los 4 repositorios (`users-api`, `auth-api`, `orders-api`, `products-api`).
3. En **Amazon DynamoDB -> Tables**: elimina las 4 tablas (`users_table`, `auth_table`, `orders_table`, `products_table`).
4. En **CloudWatch -> Log groups**: elimina los grupos `/ecs/*`.
