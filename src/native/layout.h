#pragma once
#include <QtWidgets>
namespace foldarc::layout {
constexpr int caption = 36, systemButton = 46, command = 43, field = 35;
constexpr int row = 38, header = 38, gutter = 8, icon = 16, check = 17;
constexpr int menuWidth = 52, menuHeight = 38, tabWidth = 196, status = 28;
constexpr int tree = 218, details = 300, search = 300;
constexpr int type = 74, bytes = 98, modified = 152;
inline QFont interfaceFont() {
    auto font = QFontDatabase::systemFont(QFontDatabase::GeneralFont);
    font.setPixelSize(13);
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
