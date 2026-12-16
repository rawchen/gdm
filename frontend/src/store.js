// 全局状态与事件总线
export const state = {
    tasks: new Map(),
    order: [],
    selected: new Set(),
    filter: "all",
    currentId: null,
    options: null,
    showThreads: true, // 线程细节默认展开
    detailsPaneHidden: false, // 用户主动隐藏详情面板
    pending: null, // 新建任务探测结果
};

const listeners = new Map();

export function on(event, fn) {
    if (!listeners.has(event)) listeners.set(event, new Set());
    listeners.get(event).add(fn);
}

export function emit(event, data) {
    const set = listeners.get(event);
    if (!set) return;
    set.forEach((fn) => {
        try {
            fn(data);
        } catch (e) {
            console.error(e);
        }
    });
}

export function upsertTask(task) {
    if (!task || !task.id) return;
    if (!state.tasks.has(task.id)) {
        state.order.push(task.id);
    }
    state.tasks.set(task.id, task);
}

export function removeTask(id) {
    state.tasks.delete(id);
    state.order = state.order.filter((x) => x !== id);
    state.selected.delete(id);
    if (state.currentId === id) {
        state.currentId = state.order.length ? state.order[state.order.length - 1] : null;
    }
}

export function taskList() {
    return state.order.map((id) => state.tasks.get(id)).filter(Boolean);
}

export function currentTask() {
    if (!state.currentId) return null;
    return state.tasks.get(state.currentId) || null;
}

export function selectedTasks() {
    return [...state.selected].map((id) => state.tasks.get(id)).filter(Boolean);
}

export function filteredTasks() {
    const all = taskList();
    switch (state.filter) {
        case "unfinished":
            return all.filter((t) => t.status !== "done");
        case "done":
            return all.filter((t) => t.status === "done");
        default:
            return all;
    }
}
