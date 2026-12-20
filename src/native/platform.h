#pragma once

#include <QtWidgets>

namespace platform {
void addFileActions(QMenu &menu, const QStringList &files, QWidget *window);
void putFiles(const QStringList &files, bool cut);
QString shareLabel(const QStringList &files);
void share(const QStringList &files, QWidget *window);
bool clipboardCut();
} // namespace platform
