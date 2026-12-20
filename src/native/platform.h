#pragma once

#include <QtWidgets>

namespace platform {
void addFileActions(QMenu &menu, const QStringList &files, QWidget *window);
void putFiles(const QStringList &files, bool cut);
bool clipboardCut();
} // namespace platform
