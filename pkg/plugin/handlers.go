package plugin

import (
	"encoding/json"
	"log"
	"net/http"
)

// QueryModel описывает структуру запроса
type QueryModel struct {
	Job      string   `json:"job"`      // Выбранная job
	Logs     []string `json:"logs"`     // Выбранные логи
	TimeFrom int64    `json:"timeFrom"` // Начало периода
	TimeTo   int64    `json:"timeTo"`   // Конец периода
}

// handleLogQuery обрабатывает запросы на скачивание логов
func HandleLogQuery(w http.ResponseWriter, r *http.Request) {
	// Декодируем запрос
	var query QueryModel
	if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		log.Printf("Error decoding request body: %v", err)
		return
	}

	// Логируем полученные данные для отладки
	log.Printf("Received query: %+v", query)

	// Здесь вы можете вызвать функцию для взаимодействия с Loki
	// Пока просто возвращаем тестовый ответ
	response := map[string]string{
		"status":  "ok",
		"message": "Request received",
	}

	// Отправляем JSON-ответ
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(response)
}
