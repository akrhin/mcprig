package manager

// parentWatchdogEnv — переменная окружения с номером дескриптора read-конца
// pipe, который панель держит открытым на время жизни набора: закрытие pipe
// (смерть панели, включая SIGKILL) даёт EOF и штатную остановку serve.
const parentWatchdogEnv = "MCPRIG_PARENT_WATCHDOG_FD"
