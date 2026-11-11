# 第三批：生产任务事件序列修复

生产 Panel 8163a5b / schema27 的 Supervisor 默认安装成功；卸载创建返回500。
只读检查证实 software_task_events 最大id=21，而序列last_value=16。显式导入历史id未同步serial，新的created事件主键冲突。不得通过修改任务成功状态处理。

增加 panel-migrate --repair-sequences software_task_events 正式显式维护模式：不应用schema、不导入数据、不恢复旧快照；仅允许Panel归属表，事务表锁及5秒锁超时，序列只前进不倒退，返回脱敏前后值。SQLite导入提交后同步归属serial以防再次出现。

单元检查覆盖16/21前进、已领先/空表/相等不回退和拒绝非归属表。生产维护和卸载重验结果待执行，不能以本地检查代替真实通过。
