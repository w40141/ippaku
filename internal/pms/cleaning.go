package pms

// StartCleaning は「要清掃」の部屋を「清掃中」にする。
func (h *Hotel) StartCleaning(number string) error {
	return h.moveCleaning(number, Dirty, Cleaning, TaskOpen, TaskInProgress)
}

// FinishCleaning は「清掃中」の部屋を「清掃済み」にする。
func (h *Hotel) FinishCleaning(number string) error {
	return h.moveCleaning(number, Cleaning, Clean, TaskInProgress, TaskDone)
}

// moveCleaning は部屋の清掃状態を from から to に進め、その部屋の清掃タスクも合わせて進める。
func (h *Hotel) moveCleaning(
	number string,
	from, to CleaningStatus,
	taskFrom, taskTo CleaningTaskStatus,
) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	room, ok := h.rooms[number]
	if !ok {
		return ErrNotFound
	}
	if room.Cleaning != from {
		return ErrInvalidState
	}
	room.Cleaning = to
	for _, t := range h.tasks {
		if t.RoomNumber == number && t.Status == taskFrom {
			t.Status = taskTo
		}
	}
	return nil
}

// CleaningTasks は清掃タスクを作った順に返す。
func (h *Hotel) CleaningTasks() []CleaningTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	ts := make([]CleaningTask, len(h.tasks))
	for i, t := range h.tasks {
		ts[i] = *t
	}
	return ts
}
