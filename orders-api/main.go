package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Order struct {
	ID             string  `json:"id" dynamodbav:"id"`
	CustomerName   string  `json:"customer_name" dynamodbav:"customer_name"`
	ProductSummary string  `json:"product_summary" dynamodbav:"product_summary"`
	Quantity       int     `json:"quantity" dynamodbav:"quantity"`
	Total          float64 `json:"total" dynamodbav:"total"`
	Status         string  `json:"status" dynamodbav:"status"`
	OrderDate      string  `json:"order_date" dynamodbav:"order_date"`
	UpdatedAt      string  `json:"updated_at" dynamodbav:"updated_at"`
}

type CreateOrderInput struct {
	CustomerName   string  `json:"customer_name" binding:"required"`
	ProductSummary string  `json:"product_summary" binding:"required"`
	Quantity       int     `json:"quantity" binding:"required,gt=0"`
	Total          float64 `json:"total" binding:"required,gt=0"`
	Status         string  `json:"status"`
}

type UpdateStatusInput struct {
	Status string `json:"status" binding:"required"`
}

var validStatuses = map[string]bool{
	"PENDING":    true,
	"PROCESSING": true,
	"SHIPPED":    true,
	"DELIVERED":  true,
	"CANCELLED":  true,
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func utcNow() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05")
}

func initSQLite(dbPath string) *sql.DB {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		log.Fatalf("error creando directorio de volumen: %v", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		log.Fatalf("error abriendo SQLite: %v", err)
	}

	schema := `
	CREATE TABLE IF NOT EXISTS orders (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		customer_name TEXT NOT NULL,
		product_summary TEXT NOT NULL,
		quantity INTEGER NOT NULL,
		total REAL NOT NULL,
		status TEXT NOT NULL DEFAULT 'PENDING',
		order_date TEXT NOT NULL DEFAULT (datetime('now')),
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	);`

	if _, err := db.Exec(schema); err != nil {
		log.Fatalf("error inicializando tabla orders: %v", err)
	}
	return db
}

func initDynamo(ctx context.Context, awsRegion, endpoint string) *dynamodb.Client {
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(awsRegion))
	if err != nil {
		log.Fatalf("error cargando configuración AWS: %v", err)
	}
	return dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
	})
}

func main() {
	dbBackend := strings.ToLower(envOrDefault("DB_BACKEND", "sqlite"))
	dbPath := envOrDefault("DB_PATH", "/data/orders.db")
	port := envOrDefault("PORT", "8002")
	awsRegion := envOrDefault("AWS_REGION", envOrDefault("AWS_DEFAULT_REGION", "us-east-1"))
	dynamoTable := envOrDefault("DYNAMODB_TABLE", "orders_table")
	dynamoEndpoint := strings.TrimSpace(os.Getenv("DYNAMODB_ENDPOINT"))

	var sqliteDB *sql.DB
	var dynamoClient *dynamodb.Client

	if dbBackend == "dynamodb" {
		dynamoClient = initDynamo(context.Background(), awsRegion, dynamoEndpoint)
		log.Printf("Orders API (Go/Gin) usando Amazon DynamoDB tabla %s en %s", dynamoTable, awsRegion)
	} else {
		sqliteDB = initSQLite(dbPath)
		defer sqliteDB.Close()
		log.Printf("Orders API (Go/Gin) usando SQLite en %s", dbPath)
	}

	router := gin.Default()

	router.GET("/health", func(c *gin.Context) {
		var count int
		if dbBackend == "dynamodb" {
			out, err := dynamoClient.Scan(c.Request.Context(), &dynamodb.ScanInput{
				TableName: aws.String(dynamoTable),
				Select:    types.SelectCount,
			})
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"status": "ERROR", "error": err.Error()})
				return
			}
			count = int(out.Count)
		} else {
			_ = sqliteDB.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count)
		}

		targetDB := dbPath
		region := "local"
		if dbBackend == "dynamodb" {
			targetDB = dynamoTable
			region = awsRegion
		}

		c.JSON(http.StatusOK, gin.H{
			"service":  "orders-api",
			"language": "Go / Gin",
			"status":   "UP",
			"backend":  dbBackend,
			"database": targetDB,
			"region":   region,
			"records":  count,
		})
	})

	router.POST("/orders", func(c *gin.Context) {
		var input CreateOrderInput
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Datos de pedido inválidos", "details": err.Error()})
			return
		}
		orderStatus := strings.ToUpper(strings.TrimSpace(input.Status))
		if orderStatus == "" {
			orderStatus = "PENDING"
		}
		if !validStatuses[orderStatus] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Estado inválido. Use PENDING, PROCESSING, SHIPPED, DELIVERED o CANCELLED"})
			return
		}

		if dbBackend == "dynamodb" {
			now := utcNow()
			created := Order{
				ID:             uuid.NewString(),
				CustomerName:   strings.TrimSpace(input.CustomerName),
				ProductSummary: strings.TrimSpace(input.ProductSummary),
				Quantity:       input.Quantity,
				Total:          input.Total,
				Status:         orderStatus,
				OrderDate:      now,
				UpdatedAt:      now,
			}
			av, err := attributevalue.MarshalMap(created)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			_, err = dynamoClient.PutItem(c.Request.Context(), &dynamodb.PutItemInput{
				TableName: aws.String(dynamoTable),
				Item:      av,
			})
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusCreated, gin.H{"message": "Pedido creado correctamente", "data": created})
			return
		}

		res, err := sqliteDB.Exec(
			"INSERT INTO orders (customer_name, product_summary, quantity, total, status) VALUES (?, ?, ?, ?, ?)",
			strings.TrimSpace(input.CustomerName),
			strings.TrimSpace(input.ProductSummary),
			input.Quantity,
			input.Total,
			orderStatus,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		numID, _ := res.LastInsertId()
		var created Order
		var dbID int64
		_ = sqliteDB.QueryRow("SELECT id, customer_name, product_summary, quantity, total, status, order_date, updated_at FROM orders WHERE id = ?", numID).
			Scan(&dbID, &created.CustomerName, &created.ProductSummary, &created.Quantity, &created.Total, &created.Status, &created.OrderDate, &created.UpdatedAt)
		created.ID = strconv.FormatInt(dbID, 10)

		c.JSON(http.StatusCreated, gin.H{"message": "Pedido creado correctamente", "data": created})
	})

	router.GET("/orders", func(c *gin.Context) {
		if dbBackend == "dynamodb" {
			out, err := dynamoClient.Scan(c.Request.Context(), &dynamodb.ScanInput{
				TableName: aws.String(dynamoTable),
			})
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			orders := make([]Order, 0, len(out.Items))
			if err := attributevalue.UnmarshalListOfMaps(out.Items, &orders); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			sort.Slice(orders, func(i, j int) bool {
				return orders[i].OrderDate < orders[j].OrderDate
			})
			c.JSON(http.StatusOK, gin.H{"total": len(orders), "data": orders})
			return
		}

		rows, err := sqliteDB.Query("SELECT id, customer_name, product_summary, quantity, total, status, order_date, updated_at FROM orders ORDER BY id ASC")
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()

		orders := make([]Order, 0)
		for rows.Next() {
			var o Order
			var dbID int64
			if err := rows.Scan(&dbID, &o.CustomerName, &o.ProductSummary, &o.Quantity, &o.Total, &o.Status, &o.OrderDate, &o.UpdatedAt); err == nil {
				o.ID = strconv.FormatInt(dbID, 10)
				orders = append(orders, o)
			}
		}
		c.JSON(http.StatusOK, gin.H{"total": len(orders), "data": orders})
	})

	router.GET("/orders/:id", func(c *gin.Context) {
		rawID := c.Param("id")
		if dbBackend == "dynamodb" {
			out, err := dynamoClient.GetItem(c.Request.Context(), &dynamodb.GetItemInput{
				TableName: aws.String(dynamoTable),
				Key: map[string]types.AttributeValue{
					"id": &types.AttributeValueMemberS{Value: rawID},
				},
			})
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			if len(out.Item) == 0 {
				c.JSON(http.StatusNotFound, gin.H{"error": "Pedido no encontrado"})
				return
			}
			var o Order
			if err := attributevalue.UnmarshalMap(out.Item, &o); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"data": o})
			return
		}

		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID de pedido inválido"})
			return
		}
		var o Order
		var dbID int64
		err = sqliteDB.QueryRow("SELECT id, customer_name, product_summary, quantity, total, status, order_date, updated_at FROM orders WHERE id = ?", id).
			Scan(&dbID, &o.CustomerName, &o.ProductSummary, &o.Quantity, &o.Total, &o.Status, &o.OrderDate, &o.UpdatedAt)
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Pedido no encontrado"})
			return
		}
		o.ID = strconv.FormatInt(dbID, 10)
		c.JSON(http.StatusOK, gin.H{"data": o})
	})

	updateStatusHandler := func(c *gin.Context) {
		rawID := c.Param("id")
		var input UpdateStatusInput
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Debe indicar el campo status"})
			return
		}
		newStatus := strings.ToUpper(strings.TrimSpace(input.Status))
		if !validStatuses[newStatus] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Estado inválido. Use PENDING, PROCESSING, SHIPPED, DELIVERED o CANCELLED"})
			return
		}

		if dbBackend == "dynamodb" {
			out, err := dynamoClient.UpdateItem(c.Request.Context(), &dynamodb.UpdateItemInput{
				TableName: aws.String(dynamoTable),
				Key: map[string]types.AttributeValue{
					"id": &types.AttributeValueMemberS{Value: rawID},
				},
				ConditionExpression: aws.String("attribute_exists(id)"),
				UpdateExpression:    aws.String("SET #s = :s, updated_at = :u"),
				ExpressionAttributeNames: map[string]string{
					"#s": "status",
				},
				ExpressionAttributeValues: map[string]types.AttributeValue{
					":s": &types.AttributeValueMemberS{Value: newStatus},
					":u": &types.AttributeValueMemberS{Value: utcNow()},
				},
				ReturnValues: types.ReturnValueAllNew,
			})
			if err != nil {
				var condErr *types.ConditionalCheckFailedException
				if errors.As(err, &condErr) {
					c.JSON(http.StatusNotFound, gin.H{"error": "Pedido no encontrado"})
					return
				}
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			var updated Order
			if err := attributevalue.UnmarshalMap(out.Attributes, &updated); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"message": "Estado de pedido actualizado", "data": updated})
			return
		}

		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID de pedido inválido"})
			return
		}
		res, err := sqliteDB.Exec("UPDATE orders SET status = ?, updated_at = datetime('now') WHERE id = ?", newStatus, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "Pedido no encontrado"})
			return
		}

		var updated Order
		var dbID int64
		_ = sqliteDB.QueryRow("SELECT id, customer_name, product_summary, quantity, total, status, order_date, updated_at FROM orders WHERE id = ?", id).
			Scan(&dbID, &updated.CustomerName, &updated.ProductSummary, &updated.Quantity, &updated.Total, &updated.Status, &updated.OrderDate, &updated.UpdatedAt)
		updated.ID = strconv.FormatInt(dbID, 10)
		c.JSON(http.StatusOK, gin.H{"message": "Estado de pedido actualizado", "data": updated})
	}

	router.PATCH("/orders/:id/status", updateStatusHandler)
	router.PUT("/orders/:id", updateStatusHandler)

	router.DELETE("/orders/:id", func(c *gin.Context) {
		rawID := c.Param("id")
		if dbBackend == "dynamodb" {
			_, err := dynamoClient.DeleteItem(c.Request.Context(), &dynamodb.DeleteItemInput{
				TableName: aws.String(dynamoTable),
				Key: map[string]types.AttributeValue{
					"id": &types.AttributeValueMemberS{Value: rawID},
				},
				ConditionExpression: aws.String("attribute_exists(id)"),
			})
			if err != nil {
				var condErr *types.ConditionalCheckFailedException
				if errors.As(err, &condErr) {
					c.JSON(http.StatusNotFound, gin.H{"error": "Pedido no encontrado"})
					return
				}
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"message": "Pedido eliminado correctamente", "deleted_id": rawID})
			return
		}

		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ID de pedido inválido"})
			return
		}
		res, err := sqliteDB.Exec("DELETE FROM orders WHERE id = ?", id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "Pedido no encontrado"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Pedido eliminado correctamente", "deleted_id": rawID})
	})

	log.Printf("Orders API escuchando en :%s", port)
	if err := router.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
