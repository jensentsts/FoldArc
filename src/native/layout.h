#pragma once
#include "design.h"
#include <QtWidgets>
namespace foldarc::layout {
using namespace design;
inline QFont interfaceFont() {
    auto font = QFontDatabase::systemFont(QFontDatabase::GeneralFont);
    font.setPixelSize(design::body);
    font.setWeight(QFont::Normal);
    font.setHintingPreference(QFont::PreferVerticalHinting);
    font.setStyleStrategy(QFont::PreferAntialias);
    return font;
}
inline void configureWindow(QWidget &w) {
    w.setWindowFlags(Qt::Window | Qt::WindowTitleHint | Qt::WindowSystemMenuHint |
                     Qt::WindowMinMaxButtonsHint | Qt::WindowCloseButtonHint);
}
} // namespace foldarc::layout
