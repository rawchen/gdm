// 表格自适应布局
//
// 任务列表使用固定宽度的列（文件名 + 大小 + 状态 + 进度 + 剩余时间 + 传输速度 + 最后连接时间），
// 全部显示约需 834px。右侧详情面板以抽屉形式覆盖在列表之上，不占用列表宽度，
// 因此这里只需要在窗口较窄、列表可用宽度不足时逐级隐藏次要列。
//
// 这里按可用宽度分档，逐级隐藏次要列：
//   lv0 全部显示
//   lv1 隐藏「最后连接时间」
//   lv2 再隐藏「剩余时间」
//   lv3 再隐藏「传输速度」
//   lv4 再隐藏「大小」，仅保留「文件名 + 状态 + 进度」
//
// 被隐藏的「剩余时间 / 传输速度 / 大小」在详情面板中同样有展示，
// 窗口拉宽后会自动恢复，因此不会丢失信息。
// 「进度」是任务列表的核心信息，任何档位下都保留。

const $ = (id) => document.getElementById(id);

// 各档位所需的最小可用宽度（列宽 + 间距 + 内边距 + 文件名列最小宽）
const LEVELS = [
    { cls: "lv0", min: 834 },
    { cls: "lv1", min: 676 },
    { cls: "lv2", min: 558 },
    { cls: "lv3", min: 440 },
    { cls: "lv4", min: 332 },
];

// applyTableLayout 按当前可用宽度更新列表的列档位
export function applyTableLayout() {
    const wrap = $("table-wrap");
    if (!wrap) return;
    const host = wrap.parentElement; // .tasks
    const width = host ? host.clientWidth : 0;
    // 无法测量（元素尚未布局或被隐藏）时保持当前档位
    if (!width) return;

    let target = LEVELS[LEVELS.length - 1].cls;
    for (const lv of LEVELS) {
        if (width >= lv.min) {
            target = lv.cls;
            break;
        }
    }
    for (const lv of LEVELS) {
        wrap.classList.remove(lv.cls);
    }
    wrap.classList.add(target);
}
