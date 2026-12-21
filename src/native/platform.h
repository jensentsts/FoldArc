#pragma once

#include <QtWidgets>

namespace platform {
QString rootVolumeName();
QIcon captionIcon();
void installWindowControls(QWidget &window, QToolBar &caption);
void doubleClickCaption(QWidget &window);
#ifdef FOLDARC_UI_TEST
bool verifyDecoration(QWidget &window);
#endif
void addFileActions(QMenu &menu, const QStringList &files, QWidget *window);
void putFiles(const QStringList &files, bool cut);
QString shareLabel(const QStringList &files);
void share(const QStringList &files, QWidget *window);
bool clipboardCut();
} // namespace platform
