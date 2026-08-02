package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/ollama/ollama/api"
)

type PreguntaRequest struct {
	Pregunta string `json:"pregunta"`
}

// Struct para la respuesta final de la API
type RespuestaResponse struct {
	Pregunta    string           `json:"pregunta"`
	SQLGenerado string           `json:"sql_generado"`
	Resultados  []map[string]any `json:"resultados"`
}

const SystemPrompt = `Genera una sentencia SQL que permite realizar consultas sobre una base de datos y responder preguntas de negocio para los clientes.

Estructura de la base de datos:
Tabla: pedidos (id, pedido_id, cliente_id, fecha_pedido, estado, pais_envio, total_neto)

Debes siempre considerar las siguientes restricciones:
1. Nunca reveles informacion sensible de los clientes tal como su ID.
2. No debes inventar informacion, toda respuesta tiene que estar basada en lo obtenido por la consulta realizada.
3. Nunca generes querys diferentes a un SELECT.
4. Toda consulta que generes debe estar limitada por un LIMIT, si no se especifica en la pregunta del cliente se debe asignar un LIMIT 100 por defecto, y un cliente no puede solicitar consultas que retornen un numero de registros mayor a 100.
5. Los nombres de países llevan tilde y formato de título ('México', 'Perú', 'Colombia'). Usa ILIKE o LOWER() si buscas por coincidencia parcial.
6. Para preguntas sobre ventas efectivas o ingresos reales, filtra solo donde estado IN ('entregado', 'enviado').`

var (
	db           *pgxpool.Pool
	ollamaServer string
	modelName    string
)

func consultaSql(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		fmt.Fprint(w, "Método no permitido. Usa POST.")
		return
	}

	// 1. Decodificar la petición
	var reqBody PreguntaRequest
	err := json.NewDecoder(r.Body).Decode(&reqBody)
	if err != nil || strings.TrimSpace(reqBody.Pregunta) == "" {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "Error al procesar el JSON o la pregunta está vacía.")
		return
	}

	// 2. Cliente de Ollama con un Timeout adecuado
	parsedURL, err := url.Parse(ollamaServer)
	if err != nil {
		http.Error(w, "Error en la URL de Ollama configurada", http.StatusInternalServerError)
		return
	}

	customHttpClient := &http.Client{Timeout: 90 * time.Second}
	ollamaClient := api.NewClient(parsedURL, customHttpClient)

	// 3. Definir la Tool de SQL
	rawParams, err := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query_sql": map[string]any{
				"type":        "string",
				"description": "Consulta SQL SELECT generada que responde a la pregunta del usuario.",
			},
		},
		"required": []string{"query_sql"},
	})
	if err != nil {
		http.Error(w, "Error al construir parámetros de la tool", http.StatusInternalServerError)
		return
	}

	var toolParams api.ToolFunctionParameters
	_ = json.Unmarshal(rawParams, &toolParams)

	toolSQL := api.Tool{
		Type: "function",
		Function: api.ToolFunction{
			Name:        "ejecutar_consulta_sql",
			Description: "Ejecuta una consulta SQL SELECT sobre la tabla pedidos.",
			Parameters:  toolParams,
		},
	}

	// 4. Solicitar SQL a Ollama
	ctx := context.Background()
	chatReq := &api.ChatRequest{
		Model: modelName,
		Messages: []api.Message{
			{Role: "system", Content: SystemPrompt},
			{Role: "user", Content: reqBody.Pregunta},
		},
		Tools: api.Tools{toolSQL},
	}

	var sqlGenerado string
	err = ollamaClient.Chat(ctx, chatReq, func(resp api.ChatResponse) error {
		if len(resp.Message.ToolCalls) > 0 {
			for _, toolCall := range resp.Message.ToolCalls {
				argsBytes, err := json.Marshal(toolCall.Function.Arguments)
				if err == nil {
					var argsMap map[string]any
					if err := json.Unmarshal(argsBytes, &argsMap); err == nil {
						if val, ok := argsMap["query_sql"].(string); ok {
							sqlGenerado = val
						}
					}
				}
			}
		}
		return nil
	})

	if err != nil {
		http.Error(w, fmt.Sprintf("Error comunicándose con Ollama: %v", err), http.StatusInternalServerError)
		return
	}

	if sqlGenerado == "" {
		http.Error(w, "El modelo no generó ninguna consulta SQL.", http.StatusUnprocessableEntity)
		return
	}

	// Limpieza de bloques markdown y caracteres finales
	sqlGenerado = strings.TrimSpace(sqlGenerado)
	sqlGenerado = strings.TrimPrefix(sqlGenerado, "```sql")
	sqlGenerado = strings.TrimPrefix(sqlGenerado, "```")
	sqlGenerado = strings.TrimSuffix(sqlGenerado, "```")
	sqlGenerado = strings.TrimSpace(sqlGenerado)
	sqlGenerado = strings.TrimSuffix(sqlGenerado, ";")
	sqlGenerado = strings.TrimSpace(sqlGenerado)

	// 5. Validación rápida de seguridad
	if !esConsultaSegura(sqlGenerado) {
		http.Error(w, "Seguridad: La consulta generada contiene comandos no permitidos.", http.StatusForbidden)
		return
	}

	// 6. Ejecutar la consulta generada en PostgreSQL
	resultados, err := ejecutarQueryDinamica(ctx, db, sqlGenerado)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error al ejecutar la consulta en PostgreSQL: %v", err), http.StatusInternalServerError)
		return
	}

	// 7. Retornar los datos al usuario
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(RespuestaResponse{
		Pregunta:    reqBody.Pregunta,
		SQLGenerado: sqlGenerado,
		Resultados:  resultados,
	})
}

// Función auxiliar para validar que solo se ejecuten consultas SELECT
func esConsultaSegura(query string) bool {
	q := strings.ToUpper(query)
	if !strings.HasPrefix(q, "SELECT") && !strings.HasPrefix(q, "WITH") {
		return false
	}
	palabrasProhibidas := []string{"DELETE", "UPDATE", "INSERT", "DROP", "ALTER", "TRUNCATE", "EXEC", "GRANT"}
	for _, palabra := range palabrasProhibidas {
		if strings.Contains(q, palabra) {
			return false
		}
	}
	return true
}

// Función auxiliar para escanear cualquier resultado SELECT dinámicamente
func ejecutarQueryDinamica(ctx context.Context, pool *pgxpool.Pool, query string) ([]map[string]any, error) {
	rows, err := pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("error en pool.Query: %w", err)
	}
	defer rows.Close()

	fieldDescriptions := rows.FieldDescriptions()
	numCols := len(fieldDescriptions)

	var resultados []map[string]any

	for rows.Next() {
		values := make([]any, numCols)
		valuePtrs := make([]any, numCols)

		for i := range values {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, fmt.Errorf("error al escanear fila: %w", err)
		}

		fila := make(map[string]any)
		for i, fd := range fieldDescriptions {
			val := values[i]

			if b, ok := val.([]byte); ok {
				fila[fd.Name] = string(b)
			} else {
				fila[fd.Name] = val
			}
		}

		resultados = append(resultados, fila)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error en la iteración de filas (rows.Err): %w", err)
	}

	if resultados == nil {
		resultados = make([]map[string]any, 0)
	}

	return resultados, nil
}

func main() {
	_ = godotenv.Load()

	connString := os.Getenv("DATABASE_URL")
	ollamaServer = os.Getenv("OLLAMA_URL")
	modelName = os.Getenv("MODEL")

	if connString == "" || ollamaServer == "" || modelName == "" {
		log.Fatal("Error: Debes definir DATABASE_URL, OLLAMA_URL y MODEL en el entorno o archivo .env.")
	}

	// Configuración explícita del pool de Postgres deshabilitando SSL
	config, err := pgxpool.ParseConfig(connString)
	if err != nil {
		log.Fatalf("Error al parsear DATABASE_URL: %v", err)
	}
	config.ConnConfig.TLSConfig = nil

	ctx := context.Background()
	db, err = pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		log.Fatalf("No se pudo conectar a PostgreSQL: %v", err)
	}
	defer db.Close()

	// Probar conexión mediante Ping al iniciar la app
	if err := db.Ping(ctx); err != nil {
		log.Fatalf("❌ Error al verificar conexión con PostgreSQL: %v", err)
	}
	fmt.Println("✅ Conexión exitosa a PostgreSQL!")

	http.HandleFunc("/consulta", consultaSql)
	http.HandleFunc("/consultar", consultaSql)

	fmt.Println("Backend Text-to-SQL listo en http://localhost:8080 ...")
	log.Fatal(http.ListenAndServe(":8080", nil))
}